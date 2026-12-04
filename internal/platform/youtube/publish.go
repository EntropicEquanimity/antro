package youtube

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/EntropicEquanimity/antro/internal/platform"
)

// Validate implements platform.Publisher. It checks what YouTube would refuse.
func (y *YouTube) Validate(_ context.Context, p platform.Post) []platform.Problem {
	var ps []platform.Problem
	bad := func(field, msg string) { ps = append(ps, platform.Problem{Field: field, Message: msg, Blocking: true}) }
	title := strings.TrimSpace(p.Title)
	switch {
	case title == "":
		bad("title", "A title is required.")
	case utf8.RuneCountInString(title) > 100:
		bad("title", "Title is longer than 100 characters.")
	}
	if strings.ContainsAny(p.Title+p.Description, "<>") {
		bad("description", "YouTube doesn't allow < or > in the title or description.")
	}
	if len(description(p)) > 5000 {
		bad("description", "Description is longer than 5,000 bytes.")
	}
	tagLen := 0
	for _, t := range p.Tags {
		tagLen += utf8.RuneCountInString(t)
		if strings.Contains(t, " ") {
			tagLen += 2 // YouTube counts the quotes it adds
		}
	}
	if tagLen > 500 {
		bad("tags", "Tags add up to more than 500 characters.")
	}
	if p.Format != platform.Long && p.Format != platform.Short {
		bad("format", "YouTube takes long videos and Shorts only.")
	}
	if fi, err := os.Stat(p.MediaPath); err != nil {
		bad("media", "Video file not found: "+p.MediaPath)
	} else if fi.Size() == 0 {
		bad("media", "Video file is empty.")
	}
	if p.Thumbnail != "" {
		if fi, err := os.Stat(p.Thumbnail); err != nil {
			bad("thumbnail", "Thumbnail not found: "+p.Thumbnail)
		} else if fi.Size() > 2<<20 {
			bad("thumbnail", "Thumbnail is larger than 2 MB.")
		} else if thumbType(p.Thumbnail) == "" {
			bad("thumbnail", "Thumbnail must be a JPG or PNG.")
		}
	}
	if _, ok := p.Fields["made_for_kids"].(bool); !ok {
		bad("made_for_kids", `Choose whether the video is "made for kids" (YouTube requires an answer).`)
	}
	priv := field(p, "privacy", "public")
	if priv != "public" && priv != "unlisted" && priv != "private" {
		bad("privacy", "Visibility must be public, unlisted or private.")
	}
	if p.ReleaseAt != nil && y.scheduled(p) {
		if priv != "public" {
			bad("privacy", "YouTube can only schedule a video to go public. Choose public, or clear the release time.")
		}
	}
	return ps
}

// scheduled reports whether p releases later (more than a minute from now).
func (y *YouTube) scheduled(p platform.Post) bool {
	return p.ReleaseAt != nil && p.ReleaseAt.After(y.o.Clock.Now().Add(time.Minute))
}

func field(p platform.Post, key, def string) string {
	if v, ok := p.Fields[key].(string); ok && v != "" {
		return v
	}
	return def
}

func boolField(p platform.Post, key string, def bool) bool {
	if v, ok := p.Fields[key].(bool); ok {
		return v
	}
	return def
}

func description(p platform.Post) string {
	d := p.Description
	if p.Format == platform.Short && boolField(p, "shorts_hashtag", false) && !strings.Contains(strings.ToLower(d), "#shorts") {
		if d != "" {
			d += "\n\n"
		}
		d += "#Shorts"
	}
	return d
}

type videoSnippet struct {
	Title           string   `json:"title"`
	Description     string   `json:"description"`
	Tags            []string `json:"tags,omitempty"`
	CategoryID      string   `json:"categoryId"`
	DefaultLanguage string   `json:"defaultLanguage,omitempty"`
}

type videoStatus struct {
	PrivacyStatus           string `json:"privacyStatus"`
	PublishAt               string `json:"publishAt,omitempty"`
	SelfDeclaredMadeForKids bool   `json:"selfDeclaredMadeForKids"`
	ContainsSyntheticMedia  bool   `json:"containsSyntheticMedia"`
}

type video struct {
	ID      string        `json:"id,omitempty"`
	Snippet *videoSnippet `json:"snippet,omitempty"`
	Status  *videoStatus  `json:"status,omitempty"`
}

// resource builds the video resource. A scheduled post is private with
// publishAt; YouTube flips it to public at that time even if the PC is off.
func (y *YouTube) resource(p platform.Post) video {
	st := &videoStatus{
		PrivacyStatus:           field(p, "privacy", "public"),
		SelfDeclaredMadeForKids: boolField(p, "made_for_kids", false),
		ContainsSyntheticMedia:  boolField(p, "synthetic_media", false),
	}
	if y.scheduled(p) {
		st.PrivacyStatus = "private"
		st.PublishAt = p.ReleaseAt.UTC().Format(time.RFC3339)
	}
	return video{
		ID: p.RemoteID,
		Snippet: &videoSnippet{
			Title: strings.TrimSpace(p.Title), Description: description(p), Tags: p.Tags,
			CategoryID: field(p, "category_id", "20"), DefaultLanguage: field(p, "default_language", ""),
		},
		Status: st,
	}
}

func (y *YouTube) result(v video) platform.Result {
	r := platform.Result{RemoteID: v.ID, Permalink: "https://youtu.be/" + v.ID}
	if v.Status != nil {
		r.State = v.Status.PrivacyStatus
		if v.Status.PublishAt != "" {
			if t, err := time.Parse(time.RFC3339, v.Status.PublishAt); err == nil {
				r.ReleaseAt = &t
				r.State = "private, goes public at release time"
			}
		}
	}
	return r
}

// resumeState is what we keep so an interrupted upload continues where it stopped.
type resumeState struct {
	URL     string `json:"url"`
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	ModTime int64  `json:"mod_time"`
}

const maxRetries = 8

// Upload implements platform.Publisher with YouTube's resumable upload protocol.
func (y *YouTube) Upload(ctx context.Context, s platform.Session, p platform.Post, progress platform.Progress) (platform.Result, error) {
	if ps := y.Validate(ctx, p); platform.HasProblems(ps) {
		return platform.Result{}, fmt.Errorf("not valid for YouTube: %s", ps[0].Message)
	}
	if progress == nil {
		progress = func(int64, int64) {}
	}
	f, err := os.Open(p.MediaPath)
	if err != nil {
		return platform.Result{}, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return platform.Result{}, err
	}
	size := fi.Size()
	c := noRedirect(s.Client)

	st, resumed := y.loadResume(ctx, p.Key, p.MediaPath, fi)
	if !resumed {
		if st, err = y.startSession(ctx, c, p, fi); err != nil {
			return platform.Result{}, err
		}
	}

	var v video
	restarted := false
	offset, done, err := y.query(ctx, c, st, &v)
	for err == nil && !done {
		progress(offset, size)
		end := min(offset+y.o.ChunkSize, size) - 1
		offset, done, err = y.putChunk(ctx, c, st, f, offset, end, &v)
		if err != nil {
			var ae *APIError
			if errors.As(err, &ae) && (ae.Status == http.StatusNotFound || ae.Status == http.StatusGone) && !restarted {
				// The session expired (they last about a week). Start over once.
				restarted = true
				y.clearResume(ctx, p.Key)
				if st, err = y.startSession(ctx, c, p, fi); err != nil {
					break
				}
				offset, done, err = 0, false, nil
				continue
			}
			if !retryable(err) {
				break
			}
			offset, done, err = y.retryQuery(ctx, c, st, &v)
		}
	}
	if err != nil {
		return platform.Result{}, err
	}
	progress(size, size)
	y.clearResume(ctx, p.Key)

	res := y.result(v)
	if p.Thumbnail != "" {
		if err := y.setThumbnail(ctx, s.Client, res.RemoteID, p.Thumbnail); err != nil {
			res.Warnings = append(res.Warnings, "Video uploaded, but the thumbnail failed: "+err.Error())
		}
	}
	return res, nil
}

func noRedirect(c *http.Client) *http.Client {
	if c == nil {
		c = http.DefaultClient
	}
	cc := *c
	// 308 means "resume incomplete" here, never a redirect.
	cc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &cc
}

func (y *YouTube) loadResume(ctx context.Context, key, path string, fi os.FileInfo) (resumeState, bool) {
	if y.o.Resume == nil || key == "" {
		return resumeState{}, false
	}
	raw, ok := y.o.Resume.Load(ctx, key)
	if !ok {
		return resumeState{}, false
	}
	var st resumeState
	if json.Unmarshal([]byte(raw), &st) != nil || st.URL == "" || st.Path != path || st.Size != fi.Size() || st.ModTime != fi.ModTime().UnixNano() {
		y.clearResume(ctx, key) // file changed: the old session is useless
		return resumeState{}, false
	}
	return st, true
}

func (y *YouTube) clearResume(ctx context.Context, key string) {
	if y.o.Resume != nil && key != "" {
		y.o.Resume.Clear(ctx, key)
	}
}

func (y *YouTube) startSession(ctx context.Context, c *http.Client, p platform.Post, fi os.FileInfo) (resumeState, error) {
	if err := y.spend(ctx, CostInsert); err != nil {
		return resumeState{}, err
	}
	q := url.Values{}
	q.Set("uploadType", "resumable")
	q.Set("part", "snippet,status")
	q.Set("notifySubscribers", strconv.FormatBool(boolField(p, "notify_subscribers", true)))
	body, _ := json.Marshal(y.resource(p))
	req, err := http.NewRequestWithContext(ctx, "POST", y.o.UploadBase+"/videos?"+q.Encode(), strings.NewReader(string(body)))
	if err != nil {
		return resumeState{}, err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("X-Upload-Content-Length", strconv.FormatInt(fi.Size(), 10))
	req.Header.Set("X-Upload-Content-Type", videoType(p.MediaPath))
	resp, err := c.Do(req)
	if err != nil {
		return resumeState{}, wrapTransport(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return resumeState{}, apiError(resp)
	}
	loc := resp.Header.Get("Location")
	if loc == "" {
		return resumeState{}, errors.New("YouTube did not return an upload session URL")
	}
	st := resumeState{URL: loc, Path: p.MediaPath, Size: fi.Size(), ModTime: fi.ModTime().UnixNano()}
	if y.o.Resume != nil && p.Key != "" {
		b, _ := json.Marshal(st)
		y.o.Resume.Save(ctx, p.Key, string(b))
	}
	return st, nil
}

// query asks how much of the file YouTube already has.
func (y *YouTube) query(ctx context.Context, c *http.Client, st resumeState, v *video) (int64, bool, error) {
	req, err := http.NewRequestWithContext(ctx, "PUT", st.URL, http.NoBody)
	if err != nil {
		return 0, false, err
	}
	req.Header.Set("Content-Range", fmt.Sprintf("bytes */%d", st.Size))
	return y.handleChunkResponse(c, req, v)
}

func (y *YouTube) putChunk(ctx context.Context, c *http.Client, st resumeState, f *os.File, start, end int64, v *video) (int64, bool, error) {
	req, err := http.NewRequestWithContext(ctx, "PUT", st.URL, io.NewSectionReader(f, start, end-start+1))
	if err != nil {
		return start, false, err
	}
	req.ContentLength = end - start + 1
	req.Header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, st.Size))
	off, done, err := y.handleChunkResponse(c, req, v)
	if err != nil {
		return start, false, err
	}
	return off, done, nil
}

func (y *YouTube) handleChunkResponse(c *http.Client, req *http.Request, v *video) (int64, bool, error) {
	resp, err := c.Do(req)
	if err != nil {
		return 0, false, wrapTransport(err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusCreated:
		return 0, true, json.NewDecoder(resp.Body).Decode(v)
	case resp.StatusCode == http.StatusPermanentRedirect: // 308 Resume Incomplete
		_, _ = io.Copy(io.Discard, resp.Body)
		r := resp.Header.Get("Range") // "bytes=0-12345"
		if r == "" {
			return 0, false, nil
		}
		i := strings.LastIndexByte(r, '-')
		last, err := strconv.ParseInt(r[i+1:], 10, 64)
		if err != nil {
			return 0, false, fmt.Errorf("bad Range header %q", r)
		}
		return last + 1, false, nil
	default:
		return 0, false, apiError(resp)
	}
}

// retryQuery waits with exponential backoff and asks where to continue.
func (y *YouTube) retryQuery(ctx context.Context, c *http.Client, st resumeState, v *video) (int64, bool, error) {
	delay := y.o.Retry
	var err error
	for i := 0; i < maxRetries; i++ {
		select {
		case <-ctx.Done():
			return 0, false, ctx.Err()
		case <-time.After(delay):
		}
		var off int64
		var done bool
		off, done, err = y.query(ctx, c, st, v)
		if err == nil || !retryable(err) {
			return off, done, err
		}
		delay = min(delay*2, 2*time.Minute)
	}
	return 0, false, fmt.Errorf("upload kept failing after %d retries: %w", maxRetries, err)
}

func retryable(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, platform.ErrReauth) {
		return false
	}
	var ae *APIError
	if errors.As(err, &ae) {
		return ae.Status >= 500 || ae.Status == http.StatusTooManyRequests
	}
	return true // network errors
}

func (y *YouTube) setThumbnail(ctx context.Context, c *http.Client, videoID, path string) error {
	if err := y.spend(ctx, CostThumbnail); err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	req, err := http.NewRequestWithContext(ctx, "POST", y.o.UploadBase+"/thumbnails/set?videoId="+url.QueryEscape(videoID), f)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", thumbType(path))
	return do(c, req, nil)
}

// UpdateScheduled implements platform.Publisher: change title, description,
// release time and so on of an uploaded video.
func (y *YouTube) UpdateScheduled(ctx context.Context, s platform.Session, p platform.Post) error {
	if p.RemoteID == "" {
		return errors.New("video has not been uploaded yet")
	}
	if err := y.spend(ctx, CostUpdate); err != nil {
		return err
	}
	return y.sendJSON(ctx, s.Client, "PUT", y.o.APIBase+"/videos?part=snippet,status", y.resource(p), nil)
}

// CancelScheduled implements platform.Publisher: the video stays on the
// channel as private, with no release time. It is never deleted.
func (y *YouTube) CancelScheduled(ctx context.Context, s platform.Session, p platform.Post) error {
	if p.RemoteID == "" {
		return nil
	}
	if err := y.spend(ctx, CostUpdate); err != nil {
		return err
	}
	v := video{ID: p.RemoteID, Status: &videoStatus{
		PrivacyStatus:           "private",
		SelfDeclaredMadeForKids: boolField(p, "made_for_kids", false),
		ContainsSyntheticMedia:  boolField(p, "synthetic_media", false),
	}}
	return y.sendJSON(ctx, s.Client, "PUT", y.o.APIBase+"/videos?part=status", v, nil)
}

func videoType(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".mp4", ".m4v":
		return "video/mp4"
	case ".mov":
		return "video/quicktime"
	case ".webm":
		return "video/webm"
	case ".mkv":
		return "video/x-matroska"
	case ".avi":
		return "video/x-msvideo"
	}
	return "application/octet-stream"
}

func thumbType(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	}
	return ""
}
