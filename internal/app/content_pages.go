package app

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/EntropicEquanimity/antro/internal/content"
	"github.com/EntropicEquanimity/antro/internal/httpapi"
	"github.com/EntropicEquanimity/antro/internal/platform"
	"github.com/EntropicEquanimity/antro/internal/posts"
	"github.com/EntropicEquanimity/antro/internal/store"
)

var kindLabels = map[string]string{"long": "Video", "short": "Short", "carousel": "Carousel"}

// ContentTab is one tab on the Content page.
type ContentTab struct {
	Slug, Label string
	Count       int
}

// ContentRow is one line of the Content table.
type ContentRow struct {
	ID, Kind, KindLabel, Title, Snippet, Thumb string
	BrandName, BrandColor                      string
	CreatedBy                                  string
	CreatedAt                                  time.Time
	NextRelease, LastPublished                 *time.Time
	Posts                                      []httpapi.PostView
}

// ContentPage is the Content page's view model.
type ContentPage struct {
	Tab   string
	Tabs  []ContentTab
	Rows  []ContentRow
	Query string
	Zone  string
}

func (a *App) contentPage(r *http.Request) (any, error) {
	ctx := r.Context()
	q := r.URL.Query()
	list, err := a.Content.List(ctx, store.ContentFilter{Query: q.Get("q"), Limit: 1000})
	if err != nil {
		return nil, err
	}
	views := httpapi.ContentViews(ctx, a.Store, a.Platforms, a.Posts, list, false)
	brands := map[string]store.Brand{}
	if bl, err := a.Store.Brands().List(ctx); err == nil {
		for _, b := range bl {
			brands[b.ID] = b
		}
	}
	p := ContentPage{Tab: q.Get("tab"), Query: q.Get("q"), Zone: a.Cfg.Location().String()}
	if p.Tab == "" {
		p.Tab = "all"
	}
	counts := map[string]int{}
	for _, v := range views {
		draft := isDraft(v)
		counts["all"]++
		counts[v.Kind]++
		if draft {
			counts["drafts"]++
		}
		if p.Tab != "all" && p.Tab != v.Kind && !(p.Tab == "drafts" && draft) {
			continue
		}
		row := ContentRow{ID: v.ID, Kind: v.Kind, KindLabel: kindLabels[v.Kind], Title: v.Title, Snippet: snippet(v.Description, 110),
			CreatedBy: v.CreatedBy, CreatedAt: v.CreatedAt, Posts: v.Posts}
		if row.Title == "" {
			row.Title = "(untitled)"
		}
		if b, ok := brands[v.BrandID]; ok {
			row.BrandName, row.BrandColor = b.Name, b.Color
		}
		for _, m := range v.Media {
			if m.Role == store.RoleThumbnail {
				row.Thumb = m.URL
			}
		}
		now := a.Clock.Now()
		for _, pv := range v.Posts {
			if pv.ReleaseAt != nil && pv.ReleaseAt.After(now) && pv.State != posts.Cancelled && (row.NextRelease == nil || pv.ReleaseAt.Before(*row.NextRelease)) {
				row.NextRelease = pv.ReleaseAt
			}
			if pv.PublishedAt != nil && (row.LastPublished == nil || pv.PublishedAt.After(*row.LastPublished)) {
				row.LastPublished = pv.PublishedAt
			}
		}
		p.Rows = append(p.Rows, row)
	}
	p.Tabs = []ContentTab{{"all", "All", counts["all"]}, {"long", "Videos", counts["long"]}, {"short", "Shorts", counts["short"]},
		{"carousel", "Carousels", counts["carousel"]}, {"drafts", "Drafts", counts["drafts"]}}
	return p, nil
}

// isDraft: no posts yet, or any post still a draft.
func isDraft(v httpapi.ItemView) bool {
	if len(v.Posts) == 0 {
		return true
	}
	for _, p := range v.Posts {
		if p.State == posts.Draft {
			return true
		}
	}
	return false
}

func snippet(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// FieldInput is one platform field on a post card.
type FieldInput struct {
	platform.FieldSpec
	Str     string
	On, Set bool
}

// PostCard is one target account on the Content detail page.
type PostCard struct {
	httpapi.PostView
	Fields                          []FieldInput
	Events                          []httpapi.EventView
	Editable, Uploaded, Live        bool
	CanConfirm, CanCancel, CanRetry bool
	CanUnconfirm, CanRemove         bool
	ReleaseInput                    string // value for <input type=datetime-local>
	TitleLimit, CaptionLimit        int
	ProgressPct                     int
	CancelNote                      string
	Blocking                        bool
}

// AccountOption is an account that can be added as a target.
type AccountOption struct {
	ID, Label, BrandID string
	OK                 bool
	Why                string
}

// DetailPage is the Content detail page's view model.
type DetailPage struct {
	Item       httpapi.ItemView
	KindLabel  string
	Main       *httpapi.MediaView
	Thumb      *httpapi.MediaView
	Slides     []httpapi.MediaView
	Brands     []store.Brand
	Posts      []PostCard
	Addable    []AccountOption
	KindLocked bool
	Drafts     int // posts Confirm would release
	Working    bool
	Zone       string
}

func (a *App) contentDetailPage(r *http.Request) (any, error) {
	ctx := r.Context()
	v, err := a.Content.Get(ctx, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	iv := httpapi.ContentViews(ctx, a.Store, a.Platforms, a.Posts, []content.View{v}, true)[0]
	p := DetailPage{Item: iv, KindLabel: kindLabels[iv.Kind], Zone: a.Cfg.Location().String()}
	for i := range iv.Media {
		m := &iv.Media[i]
		switch m.Role {
		case store.RoleMain:
			p.Main = m
		case store.RoleThumbnail:
			p.Thumb = m
		case store.RoleSlide:
			p.Slides = append(p.Slides, *m)
		}
	}
	if p.Brands, err = a.Store.Brands().List(ctx); err != nil {
		return nil, err
	}
	targeted := map[string]bool{}
	for _, pv := range iv.Posts {
		targeted[pv.AccountID] = true
		if pv.State != posts.Draft {
			p.KindLocked = true
		}
		c := PostCard{PostView: pv, Editable: posts.Editable(pv.State), Uploaded: posts.Uploaded(pv.State), Live: pv.State == posts.Published,
			CanConfirm: pv.State == posts.Draft && !platform.HasProblems(pv.Problems),
			CanCancel:  posts.CanMove(pv.State, posts.Cancelled), CanRetry: pv.State == posts.Failed || pv.State == posts.Missed,
			CanUnconfirm: pv.PlatformPostID == "" && (pv.State == posts.Confirmed || pv.State == posts.Failed || pv.State == posts.Missed),
			CanRemove:    pv.PlatformPostID == "" && (pv.State == posts.Draft || pv.State == posts.Cancelled || pv.State == posts.Failed),
			Blocking:     platform.HasProblems(pv.Problems)}
		if c.CanConfirm {
			p.Drafts++
		}
		if pv.State == posts.Confirmed || pv.State == posts.Uploading || pv.State == posts.QueuedApp || pv.State == posts.Publishing {
			p.Working = true
		}
		if pv.Progress != nil && pv.Progress.Total > 0 {
			c.ProgressPct = int(pv.Progress.Sent * 100 / pv.Progress.Total)
		}
		if pv.ReleaseAt != nil {
			c.ReleaseInput = pv.ReleaseAt.In(a.Cfg.Location()).Format("2006-01-02T15:04")
		}
		if pl, ok := a.Platforms.Get(pv.Platform); ok {
			caps := pl.Capabilities()
			switch {
			case caps.CancelDeletes:
				c.CancelNote = "The scheduled post is deleted from " + caps.Name + "."
			case caps.Hold == platform.HoldApp:
				c.CancelNote = "Nothing has been published; the prepared post expires on " + caps.Name + "."
			default:
				c.CancelNote = "The video stays on " + caps.Name + " as private with no release time. antro never deletes a video."
			}
			c.TitleLimit, c.CaptionLimit = caps.TitleLimit, caps.CaptionLimit
			for _, fs := range caps.Fields {
				fi := FieldInput{FieldSpec: fs}
				if val, ok := pv.Settings[fs.Key]; ok {
					fi.Set = true
					switch x := val.(type) {
					case bool:
						fi.On = x
					default:
						fi.Str = fmt.Sprint(x)
					}
				}
				c.Fields = append(c.Fields, fi)
			}
		}
		if evs, err := a.Posts.Events(ctx, pv.ID); err == nil {
			for i := len(evs) - 1; i >= 0; i-- { // newest first
				e := evs[i]
				c.Events = append(c.Events, httpapi.EventView{At: e.At, From: e.FromState, State: e.State, StateLabel: posts.Labels[e.State], Actor: e.Actor, Message: e.Message})
			}
		}
		p.Posts = append(p.Posts, c)
	}
	accts, err := a.Store.Accounts().List(ctx)
	if err != nil {
		return nil, err
	}
	for _, acc := range accts {
		if targeted[acc.ID] {
			continue
		}
		o := AccountOption{ID: acc.ID, BrandID: acc.BrandID, Label: acc.DisplayName, OK: true}
		if pl, ok := a.Platforms.Get(acc.Platform); ok {
			caps := pl.Capabilities()
			o.Label = caps.Name + " · " + acc.DisplayName
			if _, ok := caps.Formats[platform.Format(iv.Kind)]; !ok {
				o.OK, o.Why = false, caps.Name+" can't take this format"
			}
		}
		if acc.Status != store.StatusConnected && o.OK {
			o.Why = "needs reconnecting"
		}
		p.Addable = append(p.Addable, o)
	}
	sort.Slice(p.Addable, func(i, j int) bool { return p.Addable[i].Label < p.Addable[j].Label })
	return p, nil
}
