package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Release is one published build.
type Release struct {
	Version    string    `json:"version"`
	Notes      string    `json:"notes"`
	URL        string    `json:"url"`
	Published  time.Time `json:"published"`
	Prerelease bool      `json:"prerelease"`
	Assets     []Asset   `json:"-"`
}

// Asset is a file attached to a release.
type Asset struct {
	ID   int64
	Name string
	Size int64
}

// Asset returns the asset called name.
func (r Release) Asset(name string) (Asset, bool) {
	for _, a := range r.Assets {
		if a.Name == name {
			return a, true
		}
	}
	return Asset{}, false
}

var (
	// ErrNoRelease means the repo has no (matching) release yet.
	ErrNoRelease = errors.New("no release has been published yet")
	// ErrNoToken means GitHub refused an anonymous read: the repo may be private
	// and no GitHub token was entered.
	ErrNoToken = errors.New("can't read the releases (the repo may be private): enter a GitHub token in Settings → Updates")
	// ErrBadToken means GitHub refused the token.
	ErrBadToken = errors.New("GitHub did not accept the token; check it hasn't expired and has Contents: read-only on the antro repo")
	// ErrNoAccess means the token works but can't see the repo.
	ErrNoAccess = errors.New("the token can't see the antro repo; give it access to that repository")
)

// Source is where builds come from.
type Source interface {
	// Latest returns the newest release, including pre-releases if asked.
	Latest(ctx context.Context, token string, prerelease bool) (Release, error)
	// Download writes an asset to w.
	Download(ctx context.Context, token string, a Asset, w io.Writer) error
	// CheckAccess verifies the token can read the repo.
	CheckAccess(ctx context.Context, token string) error
}

// GitHubReleases reads releases of a GitHub repo. A public repo needs no token;
// for a private one, use a fine-grained token with Contents: read-only.
type GitHubReleases struct {
	Repo      string // owner/name
	TagPrefix string // empty for antro's own v tags (v0.3.6); only a shared repo needs e.g. "antro-"
	APIBase   string // default https://api.github.com
	HTTP      *http.Client
}

func (g GitHubReleases) base() string {
	if g.APIBase != "" {
		return g.APIBase
	}
	return "https://api.github.com"
}

func (g GitHubReleases) client() *http.Client {
	if g.HTTP != nil {
		return g.HTTP
	}
	return &http.Client{Timeout: 10 * time.Minute}
}

func (g GitHubReleases) get(ctx context.Context, token, path, accept string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.base()+path, nil)
	if err != nil {
		return nil, err
	}
	if token != "" { // no token works for a public repo
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "antro-updater")
	resp, err := g.client().Do(req)
	if err != nil {
		return nil, err
	}
	switch {
	case resp.StatusCode == http.StatusOK:
		return resp, nil
	case token == "" && (resp.StatusCode == 401 || resp.StatusCode == 403 || resp.StatusCode == 404):
		resp.Body.Close()
		return nil, ErrNoToken
	}
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		resp.Body.Close()
		return nil, ErrBadToken
	case http.StatusForbidden, http.StatusNotFound:
		resp.Body.Close()
		return nil, &statusError{resp.StatusCode}
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	resp.Body.Close()
	return nil, fmt.Errorf("GitHub answered %s: %s", resp.Status, b)
}

type statusError struct{ code int }

func (e *statusError) Error() string { return "GitHub answered " + strconv.Itoa(e.code) }

func isStatus(err error, code int) bool {
	var s *statusError
	return errors.As(err, &s) && s.code == code
}

type ghRelease struct {
	TagName     string    `json:"tag_name"`
	Body        string    `json:"body"`
	HTMLURL     string    `json:"html_url"`
	Draft       bool      `json:"draft"`
	Prerelease  bool      `json:"prerelease"`
	PublishedAt time.Time `json:"published_at"`
	Assets      []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
		Size int64  `json:"size"`
	} `json:"assets"`
}

func (r ghRelease) release() Release {
	out := Release{Version: r.TagName, Notes: r.Body, URL: r.HTMLURL, Published: r.PublishedAt, Prerelease: r.Prerelease}
	for _, a := range r.Assets {
		out.Assets = append(out.Assets, Asset{ID: a.ID, Name: a.Name, Size: a.Size})
	}
	return out
}

// CheckAccess implements Source.
func (g GitHubReleases) CheckAccess(ctx context.Context, token string) error {
	resp, err := g.get(ctx, token, "/repos/"+g.Repo, "application/vnd.github+json")
	if isStatus(err, 404) || isStatus(err, 403) {
		return ErrNoAccess
	}
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// Latest implements Source. It lists recent releases and picks the highest
// version whose tag starts with TagPrefix (empty for antro's own v0.3.6 tags;
// a shared repo would use e.g. antro-v0.2.0). The returned Version has the
// prefix removed. ParseVersion accepts a leading "v".
func (g GitHubReleases) Latest(ctx context.Context, token string, prerelease bool) (Release, error) {
	resp, err := g.get(ctx, token, "/repos/"+g.Repo+"/releases?per_page=100", "application/vnd.github+json")
	if isStatus(err, 404) || isStatus(err, 403) {
		return Release{}, ErrNoAccess
	}
	if err != nil {
		return Release{}, err
	}
	defer resp.Body.Close()
	var list []ghRelease
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		return Release{}, err
	}
	var best *ghRelease
	var bestV Version
	for i, r := range list {
		if r.Draft || (r.Prerelease && !prerelease) || !strings.HasPrefix(r.TagName, g.TagPrefix) {
			continue
		}
		v, ok := ParseVersion(strings.TrimPrefix(r.TagName, g.TagPrefix))
		if !ok || (v.Prerelease() && !prerelease) {
			continue
		}
		if best == nil || bestV.Less(v) {
			best, bestV = &list[i], v
		}
	}
	if best == nil {
		return Release{}, ErrNoRelease
	}
	rel := best.release()
	rel.Version = strings.TrimPrefix(rel.Version, g.TagPrefix)
	return rel, nil
}

// Download implements Source. GitHub redirects to a storage URL; Go drops
// the Authorization header on that cross-host redirect, as storage expects.
func (g GitHubReleases) Download(ctx context.Context, token string, a Asset, w io.Writer) error {
	resp, err := g.get(ctx, token, "/repos/"+g.Repo+"/releases/assets/"+strconv.FormatInt(a.ID, 10), "application/octet-stream")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	n, err := io.Copy(w, resp.Body)
	if err != nil {
		return err
	}
	if a.Size > 0 && n != a.Size {
		return fmt.Errorf("download of %s stopped at %d of %d bytes", a.Name, n, a.Size)
	}
	return nil
}
