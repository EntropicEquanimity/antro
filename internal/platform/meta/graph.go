// Package meta is the part of the Instagram and Facebook modules that is the
// same for both: the Meta app credentials, the sign-in that grants Pages and
// their Instagram accounts, and a small Graph API client.
//
// One sign-in gives one token per Page; Instagram publishing uses the token
// of the Page the Instagram account is linked to, so both modules get an
// ordinary authorised http.Client from antro and never see the database.
package meta

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/EntropicEquanimity/antro/internal/platform"
)

// DefaultVersion is the Graph API version used. Meta supports each version for
// at least two years; change it here (or in Graph) when it is retired.
const DefaultVersion = "v23.0"

// Graph is a minimal Graph API client. The zero value talks to Meta.
type Graph struct {
	Version string
	// Base URLs, overridable in tests.
	Base        string // https://graph.facebook.com
	VideoBase   string // https://graph-video.facebook.com
	RUploadBase string // https://rupload.facebook.com
}

// V is the API version in use.
func (g Graph) V() string {
	if g.Version == "" {
		return DefaultVersion
	}
	return g.Version
}

func orDefault(v, d string) string {
	if v == "" {
		return d
	}
	return strings.TrimRight(v, "/")
}

// URL returns the Graph URL of path ("me/accounts", "123/media").
func (g Graph) URL(path string, q url.Values) string {
	u := orDefault(g.Base, "https://graph.facebook.com") + "/" + g.V() + "/" + strings.TrimLeft(path, "/")
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	return u
}

// VideoURL returns the graph-video URL of path, used for resumable Page video uploads.
func (g Graph) VideoURL(path string) string {
	return orDefault(g.VideoBase, "https://graph-video.facebook.com") + "/" + g.V() + "/" + strings.TrimLeft(path, "/")
}

// RUploadURL returns the rupload URL of path, used for Reel and Instagram video bytes.
func (g Graph) RUploadURL(path string) string {
	return orDefault(g.RUploadBase, "https://rupload.facebook.com") + "/" + strings.TrimLeft(path, "/")
}

// Get calls GET path?q and decodes the JSON answer into out (may be nil).
func (g Graph) Get(ctx context.Context, c *http.Client, path string, q url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, "GET", g.URL(path, q), nil)
	if err != nil {
		return err
	}
	return Do(c, req, out)
}

// Post calls POST path with a form body.
func (g Graph) Post(ctx context.Context, c *http.Client, path string, form url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, "POST", g.URL(path, nil), strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return Do(c, req, out)
}

// Delete calls DELETE path.
func (g Graph) Delete(ctx context.Context, c *http.Client, path string) error {
	req, err := http.NewRequestWithContext(ctx, "DELETE", g.URL(path, nil), nil)
	if err != nil {
		return err
	}
	return Do(c, req, nil)
}

// Do sends req and decodes a JSON answer; a Graph error becomes *APIError.
func Do(c *http.Client, req *http.Request, out any) error {
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		return parseError(resp.StatusCode, body)
	}
	if out == nil || len(bytes.TrimSpace(body)) == 0 {
		return nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("unexpected answer from Meta: %w", err)
	}
	return nil
}

// FileForm builds a multipart body with fields and one file part.
func FileForm(fields url.Values, part, path string) (body io.Reader, contentType string, err error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for k, vs := range fields {
		for _, v := range vs {
			if err := w.WriteField(k, v); err != nil {
				return nil, "", err
			}
		}
	}
	if err := AddFile(w, part, path, 0, -1); err != nil {
		return nil, "", err
	}
	if err := w.Close(); err != nil {
		return nil, "", err
	}
	return &buf, w.FormDataContentType(), nil
}

// AddFile writes bytes [offset, offset+n) of the file as a form part; n < 0 means to the end.
func AddFile(w *multipart.Writer, part, path string, offset, n int64) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return err
	}
	fw, err := w.CreateFormFile(part, filepath.Base(path))
	if err != nil {
		return err
	}
	var r io.Reader = f
	if n >= 0 {
		r = io.LimitReader(f, n)
	}
	_, err = io.Copy(fw, r)
	return err
}

// APIError is an error answer from the Graph API.
type APIError struct {
	Status  int
	Code    int
	Subcode int
	Type    string
	Message string
	TraceID string
}

func parseError(status int, body []byte) error {
	var e struct {
		Error struct {
			Message string `json:"message"`
			Type    string `json:"type"`
			Code    int    `json:"code"`
			Subcode int    `json:"error_subcode"`
			Trace   string `json:"fbtrace_id"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &e) != nil || e.Error.Message == "" {
		msg := strings.TrimSpace(string(body))
		if len(msg) > 200 {
			msg = msg[:200]
		}
		return &APIError{Status: status, Message: fmt.Sprintf("HTTP %d %s", status, msg)}
	}
	return &APIError{Status: status, Code: e.Error.Code, Subcode: e.Error.Subcode, Type: e.Error.Type, Message: e.Error.Message, TraceID: e.Error.Trace}
}

func (e *APIError) Error() string {
	s := "Meta: " + e.Message
	if e.Code != 0 {
		s += fmt.Sprintf(" (code %d", e.Code)
		if e.Subcode != 0 {
			s += fmt.Sprintf("/%d", e.Subcode)
		}
		s += ")"
	}
	return s
}

// Is makes a lost or invalid token (code 190) match platform.ErrReauth, so the
// account is marked "needs reconnect".
func (e *APIError) Is(target error) bool {
	return target == platform.ErrReauth && e.Code == 190
}

// Temporary reports errors worth retrying: Meta's own server trouble and
// rate limits.
func (e *APIError) Temporary() bool {
	switch e.Code {
	case 1, 2, 4, 17, 32, 341, 613:
		return true
	}
	return e.Status >= 500
}

// IsAPI reports whether err is a Graph error with the given code.
func IsAPI(err error, code int) bool {
	var e *APIError
	return errors.As(err, &e) && e.Code == code
}
