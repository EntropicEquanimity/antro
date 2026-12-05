package instagram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/EntropicEquanimity/antro/internal/platform"
	"github.com/EntropicEquanimity/antro/internal/platform/meta"
)

// ErrLimit means Instagram's 24-hour API publishing limit is used up.
var ErrLimit = errors.New("Instagram's limit on posts made through the API is used up for now")

type resume struct {
	Container string `json:"container"`
	Uploaded  bool   `json:"uploaded"`
}

// Upload implements platform.Publisher. With a release time it prepares the
// post (Result.Prepared); without one it publishes right away.
func (i *Instagram) Upload(ctx context.Context, s platform.Session, p platform.Post, progress platform.Progress) (platform.Result, error) {
	var (
		container string
		cleanup   func()
		err       error
	)
	switch p.Format {
	case platform.Long, platform.Short:
		container, err = i.reel(ctx, s, p, progress)
	default:
		container, cleanup, err = i.carousel(ctx, s, p, progress)
	}
	if err != nil {
		return platform.Result{}, err
	}
	if cleanup != nil {
		defer cleanup()
	}
	if p.ReleaseAt != nil && p.ReleaseAt.After(i.o.Clock.Now().Add(time.Minute)) {
		i.o.Resume.Clear(ctx, p.Key)
		return platform.Result{RemoteID: container, Prepared: true, State: "ready on Instagram, not public yet"}, nil
	}
	p.RemoteID = container
	res, err := i.Publish(ctx, s, p)
	if err == nil {
		i.o.Resume.Clear(ctx, p.Key)
	}
	return res, err
}

func (i *Instagram) caption(p platform.Post) url.Values {
	v := url.Values{}
	if p.Description != "" {
		v.Set("caption", p.Description)
	}
	if b, _ := p.Fields["is_ai_generated"].(bool); b {
		v.Set("is_ai_generated", "true")
	}
	if loc := strings.TrimSpace(fmt.Sprint(p.Fields["location_id"])); loc != "" && loc != "<nil>" {
		v.Set("location_id", loc)
	}
	return v
}

func (i *Instagram) reel(ctx context.Context, s platform.Session, p platform.Post, progress platform.Progress) (string, error) {
	path := p.Main.Path
	if path == "" {
		path = p.MediaPath
	}
	var st resume
	if raw, ok := i.o.Resume.Load(ctx, p.Key); ok {
		_ = json.Unmarshal([]byte(raw), &st)
	}
	if st.Container == "" {
		v := i.caption(p)
		v.Set("media_type", "REELS")
		v.Set("upload_type", "resumable")
		if sf, ok := p.Fields["share_to_feed"].(bool); !ok || sf {
			v.Set("share_to_feed", "true")
		} else {
			v.Set("share_to_feed", "false")
		}
		if o := strings.TrimSpace(fmt.Sprint(p.Fields["cover_offset_ms"])); o != "" && o != "<nil>" {
			v.Set("thumb_offset", o)
		}
		if c := collaborators(p); len(c) > 0 {
			b, _ := json.Marshal(c)
			v.Set("collaborators", string(b))
		}
		var r struct {
			ID string `json:"id"`
		}
		if err := i.Graph.Post(ctx, s.Client, s.PlatformAccountID+"/media", v, &r); err != nil {
			return "", err
		}
		st = resume{Container: r.ID}
		i.save(ctx, p.Key, st)
	}
	if !st.Uploaded {
		if err := i.sendBytes(ctx, s.Client, st.Container, path, progress); err != nil {
			return "", err
		}
		st.Uploaded = true
		i.save(ctx, p.Key, st)
	}
	if err := i.wait(ctx, s.Client, st.Container); err != nil {
		return "", err
	}
	return st.Container, nil
}

func (i *Instagram) save(ctx context.Context, key string, st resume) {
	b, _ := json.Marshal(st)
	i.o.Resume.Save(ctx, key, string(b))
}

// sendBytes uploads a video file to a resumable container.
func (i *Instagram) sendBytes(ctx context.Context, c *http.Client, container, path string, progress platform.Progress) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", i.Graph.RUploadURL("ig-api-upload/"+i.Graph.V()+"/"+container), &countReader{f: f, total: fi.Size(), progress: progress})
	if err != nil {
		return err
	}
	req.ContentLength = fi.Size()
	req.Header.Set("offset", "0")
	req.Header.Set("file_size", strconv.FormatInt(fi.Size(), 10))
	req.Header.Set("Content-Type", "application/octet-stream")
	var out struct {
		Success bool `json:"success"`
	}
	if err := meta.Do(c, req, &out); err != nil {
		return err
	}
	return nil
}

type countReader struct {
	f        *os.File
	sent     int64
	total    int64
	progress platform.Progress
}

func (r *countReader) Read(b []byte) (int, error) {
	n, err := r.f.Read(b)
	r.sent += int64(n)
	if r.progress != nil {
		r.progress(r.sent, r.total)
	}
	return n, err
}

// wait polls a container until Instagram has finished processing it.
func (i *Instagram) wait(ctx context.Context, c *http.Client, container string) error {
	deadline := i.o.Clock.Now().Add(i.o.PollFor)
	for {
		var r struct {
			Status string `json:"status"`
			Code   string `json:"status_code"`
		}
		if err := i.Graph.Get(ctx, c, container, url.Values{"fields": {"status_code,status"}}, &r); err != nil {
			return err
		}
		switch r.Code {
		case "FINISHED", "PUBLISHED":
			return nil
		case "ERROR", "EXPIRED":
			return fmt.Errorf("Instagram could not process the media (%s): %s", r.Code, r.Status)
		}
		if i.o.Clock.Now().After(deadline) {
			return fmt.Errorf("Instagram is still processing the media after %s", i.o.PollFor)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(i.o.PollEvery):
		}
	}
}

// carousel builds a carousel (or a single image/video post for one slide) and
// returns its container id. cleanup removes the temporary Page photos.
func (i *Instagram) carousel(ctx context.Context, s platform.Session, p platform.Post, progress platform.Progress) (string, func(), error) {
	slides := slidesOf(p)
	var temp []string
	cleanup := func() {
		bg := context.WithoutCancel(ctx)
		for _, id := range temp {
			_ = i.Graph.Delete(bg, s.Client, id) // best effort; the photo was never public
		}
	}
	fail := func(err error) (string, func(), error) { cleanup(); return "", nil, err }
	single := len(slides) == 1
	var children []string
	for n, sl := range slides {
		v := url.Values{}
		if single {
			for k, vs := range i.caption(p) {
				v[k] = vs
			}
		} else {
			v.Set("is_carousel_item", "true")
		}
		if sl.Video {
			v.Set("media_type", "VIDEO") // carousel items
			if single {
				v.Set("media_type", "REELS") // Instagram publishes every standalone video as a Reel
			}
			v.Set("upload_type", "resumable")
		} else {
			imgURL, photoID, err := i.hostImage(ctx, s, sl.Path)
			if err != nil {
				return fail(fmt.Errorf("slide %d: %w", n+1, err))
			}
			temp = append(temp, photoID)
			v.Set("image_url", imgURL)
		}
		var r struct {
			ID string `json:"id"`
		}
		if err := i.Graph.Post(ctx, s.Client, s.PlatformAccountID+"/media", v, &r); err != nil {
			return fail(fmt.Errorf("slide %d: %w", n+1, err))
		}
		if sl.Video {
			if err := i.sendBytes(ctx, s.Client, r.ID, sl.Path, progress); err != nil {
				return fail(fmt.Errorf("slide %d: %w", n+1, err))
			}
		}
		if err := i.wait(ctx, s.Client, r.ID); err != nil {
			return fail(fmt.Errorf("slide %d: %w", n+1, err))
		}
		children = append(children, r.ID)
	}
	if single {
		return children[0], cleanup, nil
	}
	v := i.caption(p)
	v.Set("media_type", "CAROUSEL")
	v.Set("children", strings.Join(children, ","))
	var r struct {
		ID string `json:"id"`
	}
	if err := i.Graph.Post(ctx, s.Client, s.PlatformAccountID+"/media", v, &r); err != nil {
		return fail(err)
	}
	if err := i.wait(ctx, s.Client, r.ID); err != nil {
		return fail(err)
	}
	return r.ID, cleanup, nil
}

// hostImage puts an image on the linked Facebook Page as an unpublished photo
// and returns its public URL, because the Instagram API only takes image URLs.
// The Page token is the session's own token, so "me" is the Page.
func (i *Instagram) hostImage(ctx context.Context, s platform.Session, path string) (imgURL, photoID string, err error) {
	var pg struct {
		ID string `json:"id"`
	}
	if err = i.Graph.Get(ctx, s.Client, "me", url.Values{"fields": {"id"}}, &pg); err != nil {
		return "", "", err
	}
	body, ct, err := meta.FileForm(url.Values{"published": {"false"}}, "source", path)
	if err != nil {
		return "", "", err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", i.Graph.URL(pg.ID+"/photos", nil), body)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Content-Type", ct)
	var ph struct {
		ID string `json:"id"`
	}
	if err = meta.Do(s.Client, req, &ph); err != nil {
		return "", "", fmt.Errorf("could not place the image on the Facebook Page for Instagram to fetch: %w", err)
	}
	var im struct {
		Images []struct {
			Source string `json:"source"`
		} `json:"images"`
	}
	if err = i.Graph.Get(ctx, s.Client, ph.ID, url.Values{"fields": {"images"}}, &im); err != nil {
		return "", ph.ID, err
	}
	if len(im.Images) == 0 || im.Images[0].Source == "" {
		return "", ph.ID, errors.New("Facebook gave no public address for the image")
	}
	return im.Images[0].Source, ph.ID, nil
}

// Publish implements platform.AppPublisher: the single media_publish call.
func (i *Instagram) Publish(ctx context.Context, s platform.Session, p platform.Post) (platform.Result, error) {
	if p.RemoteID == "" {
		return platform.Result{}, errors.New("the post was not prepared on Instagram")
	}
	if err := i.checkLimit(ctx, s); err != nil {
		return platform.Result{}, err
	}
	if err := i.wait(ctx, s.Client, p.RemoteID); err != nil {
		return platform.Result{}, err
	}
	var r struct {
		ID string `json:"id"`
	}
	if err := i.Graph.Post(ctx, s.Client, s.PlatformAccountID+"/media_publish", url.Values{"creation_id": {p.RemoteID}}, &r); err != nil {
		return platform.Result{}, err
	}
	res := platform.Result{RemoteID: r.ID, State: "published"}
	var m struct {
		Permalink string `json:"permalink"`
	}
	if err := i.Graph.Get(ctx, s.Client, r.ID, url.Values{"fields": {"permalink"}}, &m); err != nil {
		res.Warnings = append(res.Warnings, "published, but the link couldn't be fetched")
	}
	res.Permalink = m.Permalink
	return res, nil
}

// checkLimit reads Instagram's own count of API posts in the last 24 hours.
func (i *Instagram) checkLimit(ctx context.Context, s platform.Session) error {
	var r struct {
		Data []struct {
			Usage  int `json:"quota_usage"`
			Config struct {
				Total int `json:"quota_total"`
			} `json:"config"`
		} `json:"data"`
	}
	if err := i.Graph.Get(ctx, s.Client, s.PlatformAccountID+"/content_publishing_limit", url.Values{"fields": {"quota_usage,config"}}, &r); err != nil {
		return nil // the check is a courtesy; publishing reports the real limit itself
	}
	if len(r.Data) > 0 && r.Data[0].Config.Total > 0 && r.Data[0].Usage >= r.Data[0].Config.Total {
		return fmt.Errorf("%w (%d of %d used in the last 24 hours)", ErrLimit, r.Data[0].Usage, r.Data[0].Config.Total)
	}
	return nil
}

// UpdateScheduled implements platform.Publisher. A prepared container can't be
// edited; the person cancels the post and makes a new one.
func (i *Instagram) UpdateScheduled(context.Context, platform.Session, platform.Post) error {
	return errors.New("Instagram can't change a post that is already prepared; cancel it and create a new one")
}

// CancelScheduled implements platform.Publisher. An unpublished container
// simply expires after 24 hours; there is nothing to remove.
func (i *Instagram) CancelScheduled(context.Context, platform.Session, platform.Post) error {
	return nil
}
