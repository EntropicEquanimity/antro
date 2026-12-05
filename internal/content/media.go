package content

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/EntropicEquanimity/antro/internal/id"
	"github.com/EntropicEquanimity/antro/internal/posts"
	"github.com/EntropicEquanimity/antro/internal/store"
	"github.com/EntropicEquanimity/antro/internal/uploads"
)

// IncomingDir is where drag-and-drop files land before they belong to an
// item (POST /api/v1/media). AddMedia moves them out of it.
func IncomingDir(mediaDir string) string { return filepath.Join(mediaDir, "incoming") }

// RemoveSlide deletes one carousel slide of an item whose posts haven't been
// confirmed yet. Only the person removes media; agents add new items instead.
func (s *Service) RemoveSlide(ctx context.Context, mediaID, actor string) (string, error) {
	if posts.IsAgent(actor) {
		return "", refuse("person_only", "Only the person can remove media.")
	}
	m, err := s.o.Store.Media().Get(ctx, mediaID)
	if err != nil {
		return "", err
	}
	if m.Role != store.RoleSlide {
		return "", refuse("not_a_slide", "Only carousel slides can be removed; replace a video or thumbnail by adding a new one.")
	}
	list, err := s.o.Store.Posts().List(ctx, store.PostFilter{ItemID: m.ItemID})
	if err != nil {
		return "", err
	}
	for _, p := range list {
		if p.State != posts.Draft && p.State != posts.Cancelled && p.State != posts.Failed {
			return "", refuse("has_live_posts", "A post of this carousel is already confirmed or uploaded; cancel it before changing the slides.")
		}
	}
	if err := s.o.Store.Media().Delete(ctx, mediaID); err != nil {
		return "", err
	}
	_ = os.Remove(m.Path)
	return m.ItemID, nil
}

// AddMedia copies a file into the item's library folder and records it. A
// file from the drag-and-drop folder is moved instead. Adding a main video
// or a thumbnail replaces the previous one.
func (s *Service) AddMedia(ctx context.Context, itemID string, in MediaIn, actor string) (store.Media, error) {
	if in.Role == "" {
		in.Role = store.RoleMain
	}
	if in.Role != store.RoleMain && in.Role != store.RoleThumbnail && in.Role != store.RoleSlide {
		return store.Media{}, refuse("bad_role", "Media role must be main, thumbnail or carousel_slide.")
	}
	item, err := s.o.Store.Content().Get(ctx, itemID)
	if err != nil {
		return store.Media{}, err
	}
	exts := uploads.VideoExts
	if in.Role == store.RoleThumbnail {
		exts = uploads.ImageExts
	} else if in.Role == store.RoleSlide {
		exts = append(append([]string{}, uploads.ImageExts...), uploads.VideoExts...)
	}
	if err := s.agentGuard(ctx, item, actor); err != nil {
		return store.Media{}, err
	}
	src, err := uploads.CleanPath(in.Path, exts)
	if err != nil {
		return store.Media{}, refuse("bad_path", "%s", err.Error())
	}
	if posts.IsAgent(actor) && !s.agentMayRead(src) {
		return store.Media{}, refuse("path_not_allowed", "Agents can only attach files from the allowed folders (agents.media_roots in config.toml); %s is outside them.", src)
	}
	fi, err := os.Stat(src)
	if err != nil || fi.IsDir() {
		return store.Media{}, refuse("file_not_found", "File not found: %s", src)
	}
	if fi.Size() == 0 {
		return store.Media{}, refuse("empty_file", "%s is empty.", filepath.Base(src))
	}
	mime := Mime(src)
	switch {
	case in.Role == store.RoleThumbnail && !strings.HasPrefix(mime, "image/"):
		return store.Media{}, refuse("not_an_image", "The thumbnail must be an image (JPG or PNG).")
	case in.Role == store.RoleMain && item.Kind != "carousel" && !strings.HasPrefix(mime, "video/"):
		return store.Media{}, refuse("not_a_video", "%s doesn't look like a video file.", filepath.Base(src))
	}

	m := store.Media{ID: id.New(), ItemID: itemID, Filename: originalName(src), Bytes: fi.Size(), Mime: mime, Role: in.Role, CreatedAt: s.o.Clock.Now()}
	dir := filepath.Join(s.o.MediaDir, itemID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return m, err
	}
	m.Path = filepath.Join(dir, m.ID+strings.ToLower(filepath.Ext(src)))
	if m.SHA256, err = s.bring(src, m.Path); err != nil {
		return m, fmt.Errorf("copying %s into the media library: %w", filepath.Base(src), err)
	}
	if s.o.Probe != nil && strings.HasPrefix(mime, "video/") {
		if p, err := s.o.Probe(ctx, m.Path); err == nil {
			m.Width, m.Height, m.DurationMS = p.Width, p.Height, p.DurationMS
		} else {
			s.o.Log.Debug("probe", "file", m.Path, "err", err)
		}
	}

	existing, err := s.o.Store.Media().ListByItem(ctx, itemID)
	if err != nil {
		return m, err
	}
	for _, old := range existing {
		if old.Role == in.Role && in.Role != store.RoleSlide {
			_ = s.o.Store.Media().Delete(ctx, old.ID)
			_ = os.Remove(old.Path)
		}
		if old.Role == store.RoleSlide && in.Role == store.RoleSlide && old.Position >= m.Position {
			m.Position = old.Position + 1
		}
	}
	if err := s.o.Store.Media().Add(ctx, m); err != nil {
		_ = os.Remove(m.Path)
		return m, err
	}
	return m, nil
}

// bring puts src at dst and returns its SHA-256. Files from the incoming
// folder are moved; others are copied (not hard-linked, so re-exporting the
// original in place can't change a scheduled upload).
func (s *Service) bring(src, dst string) (string, error) {
	inc, _ := filepath.Abs(IncomingDir(s.o.MediaDir))
	abs, _ := filepath.Abs(src)
	if s.o.MediaDir != "" && strings.HasPrefix(strings.ToLower(abs), strings.ToLower(inc)+string(filepath.Separator)) {
		if err := os.Rename(abs, dst); err == nil {
			return hashFile(dst)
		}
	}
	in, err := os.Open(src)
	if err != nil {
		return "", err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(out, h), in); err != nil {
		out.Close()
		os.Remove(dst)
		return "", err
	}
	if err := out.Close(); err != nil {
		os.Remove(dst)
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// originalName drops the "<time>-" prefix that drag-and-drop files get.
func originalName(path string) string {
	base := filepath.Base(path)
	if len(base) > 16 && base[8] == '-' && base[15] == '-' && strings.HasPrefix(base, "20") { // 20261205-013000-name.mp4
		return base[16:]
	}
	return base
}

// Mime guesses a media type from the file extension.
func Mime(path string) string {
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
	case ".wmv":
		return "video/x-ms-wmv"
	case ".mpg", ".mpeg":
		return "video/mpeg"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".bmp":
		return "image/bmp"
	}
	return "application/octet-stream"
}

// FFProbe returns a probe that runs ffprobe, or nil when it isn't installed.
// run starts the command without a console window on Windows.
func FFProbe(run func(ctx context.Context, name string, args ...string) *exec.Cmd) func(context.Context, string) (Probe, error) {
	path, err := exec.LookPath("ffprobe")
	if err != nil {
		return nil
	}
	return func(ctx context.Context, file string) (Probe, error) {
		out, err := run(ctx, path, "-v", "error", "-select_streams", "v:0", "-show_entries", "stream=width,height:format=duration", "-of", "json", file).Output()
		if err != nil {
			return Probe{}, err
		}
		var r struct {
			Streams []struct{ Width, Height int } `json:"streams"`
			Format  struct {
				Duration string `json:"duration"`
			} `json:"format"`
		}
		if err := json.Unmarshal(out, &r); err != nil {
			return Probe{}, err
		}
		var p Probe
		if len(r.Streams) > 0 {
			p.Width, p.Height = r.Streams[0].Width, r.Streams[0].Height
		}
		if d, err := strconv.ParseFloat(r.Format.Duration, 64); err == nil {
			p.DurationMS = int64(d * 1000)
		}
		return p, nil
	}
}

// agentMayRead reports whether path is inside the folders agents may use:
// the drag-and-drop folder and the configured roots. Links are resolved
// first, so a shortcut can't point outside.
func (s *Service) agentMayRead(path string) bool {
	real := func(p string) string {
		if a, err := filepath.Abs(p); err == nil {
			p = a
		}
		if r, err := filepath.EvalSymlinks(p); err == nil {
			p = r
		}
		return filepath.Clean(p)
	}
	target := real(path)
	roots := append([]string{IncomingDir(s.o.MediaDir)}, s.o.AgentRoots...)
	for _, root := range roots {
		if root == "" {
			continue
		}
		rel, err := filepath.Rel(real(root), target)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
			return true
		}
	}
	return false
}
