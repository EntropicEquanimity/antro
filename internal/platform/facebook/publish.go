package facebook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/EntropicEquanimity/antro/internal/platform"
	"github.com/EntropicEquanimity/antro/internal/platform/meta"
)

type resume struct {
	Session string `json:"session"`
	VideoID string `json:"video_id"`
	Offset  int64  `json:"offset"`
}

// Upload implements platform.Publisher.
func (f *Facebook) Upload(ctx context.Context, s platform.Session, p platform.Post, progress platform.Progress) (platform.Result, error) {
	var (
		id  string
		err error
	)
	switch p.Format {
	case platform.Long:
		id, err = f.video(ctx, s, p, progress)
	case platform.Short:
		id, err = f.reel(ctx, s, p, progress)
	default:
		id, err = f.photos(ctx, s, p)
	}
	if err != nil {
		return platform.Result{}, err
	}
	f.o.Resume.Clear(ctx, p.Key)
	res := platform.Result{RemoteID: id}
	if f.scheduled(p) {
		res.ReleaseAt, res.State = p.ReleaseAt, "scheduled on Facebook"
		return res, nil
	}
	res.State = "published"
	var m struct {
		Permalink string `json:"permalink_url"`
	}
	if err := f.Graph.Get(ctx, s.Client, id, url.Values{"fields": {"permalink_url"}}, &m); err != nil {
		res.Warnings = append(res.Warnings, "posted, but the link couldn't be fetched")
	}
	res.Permalink = trimPermalink(m.Permalink)
	return res, nil
}

func (f *Facebook) mainPath(p platform.Post) string {
	if p.Main.Path != "" {
		return p.Main.Path
	}
	return p.MediaPath
}

func (f *Facebook) schedule(p platform.Post, v url.Values) {
	if f.scheduled(p) {
		v.Set("published", "false")
		v.Set("scheduled_publish_time", strconv.FormatInt(p.ReleaseAt.Unix(), 10))
		v.Set("unpublished_content_type", "SCHEDULED")
	}
}

func (f *Facebook) save(ctx context.Context, key string, st resume) {
	b, _ := json.Marshal(st)
	f.o.Resume.Save(ctx, key, string(b))
}

// video uploads a Page video in chunks (start, transfer, finish phases).
func (f *Facebook) video(ctx context.Context, s platform.Session, p platform.Post, progress platform.Progress) (string, error) {
	path := f.mainPath(p)
	fi, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	size := fi.Size()
	var st resume
	if raw, ok := f.o.Resume.Load(ctx, p.Key); ok {
		_ = json.Unmarshal([]byte(raw), &st)
	}
	endpoint := f.Graph.VideoURL(s.PlatformAccountID + "/videos")
	if st.Session == "" {
		var r struct {
			Session string `json:"upload_session_id"`
			VideoID string `json:"video_id"`
			Start   string `json:"start_offset"`
		}
		if err := f.form(ctx, s.Client, endpoint, url.Values{"upload_phase": {"start"}, "file_size": {strconv.FormatInt(size, 10)}}, &r); err != nil {
			return "", err
		}
		st = resume{Session: r.Session, VideoID: r.VideoID}
		st.Offset, _ = strconv.ParseInt(r.Start, 10, 64)
		f.save(ctx, p.Key, st)
	}
	for st.Offset < size {
		n := f.o.ChunkSize
		if size-st.Offset < n {
			n = size - st.Offset
		}
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		_ = w.WriteField("upload_phase", "transfer")
		_ = w.WriteField("upload_session_id", st.Session)
		_ = w.WriteField("start_offset", strconv.FormatInt(st.Offset, 10))
		if err := meta.AddFile(w, "video_file_chunk", path, st.Offset, n); err != nil {
			return "", err
		}
		if err := w.Close(); err != nil {
			return "", err
		}
		req, err := http.NewRequestWithContext(ctx, "POST", endpoint, &buf)
		if err != nil {
			return "", err
		}
		req.Header.Set("Content-Type", w.FormDataContentType())
		var r struct {
			Start string `json:"start_offset"`
			End   string `json:"end_offset"`
		}
		if err := meta.Do(s.Client, req, &r); err != nil {
			return "", err
		}
		next, _ := strconv.ParseInt(r.Start, 10, 64)
		if next <= st.Offset { // Facebook asks for a different piece, or none; trust its answer
			end, _ := strconv.ParseInt(r.End, 10, 64)
			if end <= st.Offset {
				next = st.Offset + n
			}
		}
		st.Offset = next
		f.save(ctx, p.Key, st)
		if progress != nil {
			progress(min(st.Offset, size), size)
		}
	}
	v := url.Values{"upload_phase": {"finish"}, "upload_session_id": {st.Session}}
	if p.Title != "" {
		v.Set("title", p.Title)
	}
	if p.Description != "" {
		v.Set("description", p.Description)
	}
	f.schedule(p, v)
	if p.Thumbnail != "" {
		if err := f.finishWithThumb(ctx, s.Client, endpoint, v, p.Thumbnail); err != nil {
			return "", err
		}
	} else {
		var r struct {
			Success bool `json:"success"`
		}
		if err := f.form(ctx, s.Client, endpoint, v, &r); err != nil {
			return "", err
		}
	}
	return st.VideoID, nil
}

func (f *Facebook) finishWithThumb(ctx context.Context, c *http.Client, endpoint string, v url.Values, thumb string) error {
	body, ct, err := meta.FileForm(v, "thumb", thumb)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", ct)
	return meta.Do(c, req, nil)
}

func (f *Facebook) form(ctx context.Context, c *http.Client, endpoint string, v url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, strings.NewReader(v.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return meta.Do(c, req, out)
}

// reel uploads a Page Reel: start, send the bytes to the upload URL, finish.
func (f *Facebook) reel(ctx context.Context, s platform.Session, p platform.Post, progress platform.Progress) (string, error) {
	path := f.mainPath(p)
	fi, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if err := f.spend(ctx, CostReel); err != nil {
		return "", err
	}
	var st resume
	if raw, ok := f.o.Resume.Load(ctx, p.Key); ok {
		_ = json.Unmarshal([]byte(raw), &st)
	}
	endpoint := s.PlatformAccountID + "/video_reels"
	if st.VideoID == "" {
		var r struct {
			VideoID string `json:"video_id"`
			Upload  string `json:"upload_url"`
		}
		if err := f.Graph.Post(ctx, s.Client, endpoint, url.Values{"upload_phase": {"start"}}, &r); err != nil {
			return "", err
		}
		st = resume{VideoID: r.VideoID, Session: r.Upload}
		f.save(ctx, p.Key, st)
	}
	if st.Offset == 0 {
		up := st.Session
		if up == "" {
			up = f.Graph.RUploadURL("video-upload/" + f.Graph.V() + "/" + st.VideoID)
		}
		file, err := os.Open(path)
		if err != nil {
			return "", err
		}
		defer file.Close()
		req, err := http.NewRequestWithContext(ctx, "POST", up, &progressReader{r: file, total: fi.Size(), progress: progress})
		if err != nil {
			return "", err
		}
		req.ContentLength = fi.Size()
		req.Header.Set("offset", "0")
		req.Header.Set("file_size", strconv.FormatInt(fi.Size(), 10))
		req.Header.Set("Content-Type", "application/octet-stream")
		if err := meta.Do(s.Client, req, nil); err != nil {
			return "", err
		}
		st.Offset = fi.Size()
		f.save(ctx, p.Key, st)
	}
	v := url.Values{"upload_phase": {"finish"}, "video_id": {st.VideoID}, "video_state": {"PUBLISHED"}}
	if p.Description != "" {
		v.Set("description", p.Description)
	}
	if p.Title != "" {
		v.Set("title", p.Title)
	}
	if f.scheduled(p) {
		v.Set("video_state", "SCHEDULED")
		v.Set("scheduled_publish_time", strconv.FormatInt(p.ReleaseAt.Unix(), 10))
	}
	if err := f.Graph.Post(ctx, s.Client, endpoint, v, nil); err != nil {
		return "", err
	}
	f.waitReel(ctx, s.Client, st.VideoID)
	return st.VideoID, nil
}

type progressReader struct {
	r        *os.File
	sent     int64
	total    int64
	progress platform.Progress
}

func (r *progressReader) Read(b []byte) (int, error) {
	n, err := r.r.Read(b)
	r.sent += int64(n)
	if r.progress != nil {
		r.progress(r.sent, r.total)
	}
	return n, err
}

// waitReel waits for Facebook to finish processing a Reel. A timeout is not an
// error: the Reel keeps processing on Facebook's side.
func (f *Facebook) waitReel(ctx context.Context, c *http.Client, id string) {
	deadline := f.o.Clock.Now().Add(f.o.PollFor)
	for f.o.Clock.Now().Before(deadline) {
		var r struct {
			Status struct {
				Video string `json:"video_status"`
			} `json:"status"`
		}
		if err := f.Graph.Get(ctx, c, id, url.Values{"fields": {"status"}}, &r); err != nil {
			return
		}
		switch r.Status.Video {
		case "ready", "published", "scheduled", "error", "upload_complete", "":
			if r.Status.Video != "upload_complete" {
				return
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(f.o.PollEvery):
		}
	}
}

// photos posts one photo, or several as one post.
func (f *Facebook) photos(ctx context.Context, s platform.Session, p platform.Post) (string, error) {
	slides := p.Slides
	if len(slides) == 0 {
		slides = []platform.MediaFile{p.Main}
	}
	page := s.PlatformAccountID
	post := func(v url.Values, path string, out any) error {
		body, ct, err := meta.FileForm(v, "source", path)
		if err != nil {
			return err
		}
		req, err := http.NewRequestWithContext(ctx, "POST", f.Graph.URL(page+"/photos", nil), body)
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", ct)
		return meta.Do(s.Client, req, out)
	}
	if len(slides) == 1 {
		v := url.Values{}
		if p.Description != "" {
			v.Set("caption", p.Description)
		}
		f.schedule(p, v)
		var r struct {
			ID     string `json:"id"`
			PostID string `json:"post_id"`
		}
		if err := post(v, slides[0].Path, &r); err != nil {
			return "", err
		}
		if r.PostID != "" {
			return r.PostID, nil
		}
		return r.ID, nil
	}
	var media []map[string]string
	for n, sl := range slides {
		var r struct {
			ID string `json:"id"`
		}
		if err := post(url.Values{"published": {"false"}}, sl.Path, &r); err != nil {
			return "", fmt.Errorf("photo %d: %w", n+1, err)
		}
		media = append(media, map[string]string{"media_fbid": r.ID})
	}
	b, _ := json.Marshal(media)
	v := url.Values{"attached_media": {string(b)}}
	if p.Description != "" {
		v.Set("message", p.Description)
	}
	f.schedule(p, v)
	var r struct {
		ID string `json:"id"`
	}
	if err := f.Graph.Post(ctx, s.Client, page+"/feed", v, &r); err != nil {
		return "", err
	}
	return r.ID, nil
}

// UpdateScheduled implements platform.Publisher: change text and release time
// of a scheduled post or video.
func (f *Facebook) UpdateScheduled(ctx context.Context, s platform.Session, p platform.Post) error {
	if p.RemoteID == "" {
		return errors.New("the post has not been uploaded yet")
	}
	v := url.Values{}
	switch p.Format {
	case platform.Carousel:
		v.Set("message", p.Description)
	default:
		v.Set("title", p.Title)
		v.Set("description", p.Description)
	}
	if f.scheduled(p) {
		v.Set("scheduled_publish_time", strconv.FormatInt(p.ReleaseAt.Unix(), 10))
	}
	return f.Graph.Post(ctx, s.Client, p.RemoteID, v, nil)
}

// CancelScheduled implements platform.Publisher: a scheduled Facebook post has
// no "private" state to fall back to, so it is deleted from the Page.
func (f *Facebook) CancelScheduled(ctx context.Context, s platform.Session, p platform.Post) error {
	if p.RemoteID == "" {
		return nil
	}
	if err := f.Graph.Delete(ctx, s.Client, p.RemoteID); err != nil && !meta.IsAPI(err, 100) { // 100: already gone
		return err
	}
	return nil
}
