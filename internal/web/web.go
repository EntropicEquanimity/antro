// Package web serves the dashboard. Pages are server-rendered templates embedded
// in the binary; adding a page means adding an entry to Pages and, when it gets
// real content, its own template and handler.
package web

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/EntropicEquanimity/antro/internal/clock"
	"github.com/EntropicEquanimity/antro/internal/store"
)

//go:embed templates/*.html static/*
var assets embed.FS

// Page is one entry in the sidebar.
type Page struct {
	Slug      string
	Title     string
	Icon      string // SVG path data
	Milestone string // when it gets real content; "" = available now
	Blurb     string
	Href      string // an outside address: shown in the sidebar, opens in a new tab
}

// Pages is the navigation, in order. It mirrors docs/SPEC.md §13 and the prototype.
var Pages = []Page{
	{"home", "Home", "M10 20v-6h4v6h5v-8h3L12 3 2 12h3v8z", "", "", ""},
	{"setup", "Setup guide", "M12 2a10 10 0 1 0 0 20 10 10 0 0 0 0-20zm-1 15-4-4 1.4-1.4 2.6 2.6 5.6-5.6L18 10z", "", "What is left to set up, checked from antro's own state.", ""},
	{"approvals", "Approvals", "M9 16.2 4.8 12l-1.4 1.4L9 19 21 7l-1.4-1.4z", "", "Posts agents submitted that wait for you, and veto countdowns.", ""},
	{"activity", "Activity", "M3 13h2v-2H3zm0 4h2v-2H3zm0-8h2V7H3zm4 4h14v-2H7zm0 4h14v-2H7zM7 7v2h14V7z", "", "Everything agents, rules and you have done.", ""},
	{"briefs", "Briefs", "M19 3h-4.2A3 3 0 0 0 12 1a3 3 0 0 0-2.8 2H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2V5a2 2 0 0 0-2-2zm-2 14H7v-2h10zm0-4H7v-2h10zm0-4H7V7h10z", "", "Requests from you to agents.", ""},
	{"content", "Content", "M4 6h16v12H4zm2 2v8h12V8zm3 1.5 5 2.5-5 2.5z", "", "Videos, Shorts and carousels across every account.", ""},
	{"calendar", "Calendar", "M19 4h-1V2h-2v2H8V2H6v2H5a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2V6a2 2 0 0 0-2-2zm0 16H5V9h14z", "M5", "Scheduled and published posts by day.", ""},
	{"analytics", "Analytics", "M5 9h3v10H5zm5.5-5h3v15h-3zM16 13h3v6h-3z", "", "Followers and views over time.", ""},
	{"manual", "Manual queue", "M12 2a10 10 0 1 0 0 20 10 10 0 0 0 0-20zm1 15h-2v-2h2zm0-4h-2V7h2z", "", "X and TikTok posts to make by hand.", ""},
	{"accounts", "Accounts", "M16 11a3 3 0 1 0 0-6 3 3 0 0 0 0 6zm-8 0a3 3 0 1 0 0-6 3 3 0 0 0 0 6zm0 2c-2.3 0-7 1.2-7 3.5V19h14v-2.5C15 14.2 10.3 13 8 13zm8 0c-.3 0-.6 0-1 .1 1.2.8 2 2 2 3.4V19h6v-2.5c0-2.3-4.7-3.5-7-3.5z", "", "Connect brands and their platform accounts.", ""},
	{"agents", "Agents", "M20 9V7a2 2 0 0 0-2-2h-3V3h-2v2h-2V3H9v2H6a2 2 0 0 0-2 2v2H2v2h2v2H2v2h2v2a2 2 0 0 0 2 2h3v2h2v-2h2v2h2v-2h3a2 2 0 0 0 2-2v-2h2v-2h-2v-2h2V9zm-4 6H8V9h8z", "", "Agent tokens, release rules and guardrails.", ""},
	{"studio", "Studio ↗", "M12 3 2 8l10 5 8-4v6h2V8zM6 12.5V16c0 1.7 2.7 3 6 3s6-1.3 6-3v-3.5l-6 3z", "", "Videos made by the creative studio.", "http://127.0.0.1:7374"},
	{"settings", "Settings", "M19.4 13a7.5 7.5 0 0 0 0-2l2.1-1.6-2-3.5-2.5 1a7 7 0 0 0-1.7-1L15 3h-4l-.4 2.9a7 7 0 0 0-1.7 1l-2.5-1-2 3.5L6.6 11a7.5 7.5 0 0 0 0 2l-2.1 1.6 2 3.5 2.5-1c.5.4 1.1.7 1.7 1L11 21h4l.4-2.9c.6-.3 1.2-.6 1.7-1l2.5 1 2-3.5zM13 15.5a3.5 3.5 0 1 1 0-7 3.5 3.5 0 0 1 0 7z", "", "Updates, notifications, backups and where antro keeps things.", ""},
}

// StatusItem is one line on the Home page's system card.
type StatusItem struct{ Label, Value string }

// Options configure the UI.
type Options struct {
	Version  string
	Location *time.Location
	Clock    clock.Clock
	Status   func(ctx context.Context) []StatusItem
	// Notice, if set, returns a short header link shown on every page
	// (text "" = none), such as an update waiting to be installed.
	Notice func(ctx context.Context) (text, href string)
	Log    *slog.Logger
	// Data supplies a page's content. A page with an entry here and a
	// templates/page-<slug>.html template is rendered with that data; other
	// pages show their "arrives in" placeholder.
	Data map[string]func(r *http.Request) (any, error)
}

type handler struct {
	opt  Options
	tmpl *template.Template
	mux  *http.ServeMux
}

// New returns the dashboard handler.
func New(opt Options) (http.Handler, error) {
	if opt.Clock == nil {
		opt.Clock = clock.Real{}
	}
	if opt.Location == nil {
		opt.Location = time.UTC
	}
	if opt.Log == nil {
		opt.Log = slog.Default()
	}
	funcs := template.FuncMap{
		"local": func(t any) string {
			var tt time.Time
			switch v := t.(type) {
			case time.Time:
				tt = v
			case *time.Time:
				if v == nil {
					return ""
				}
				tt = *v
			default:
				return ""
			}
			if tt.IsZero() {
				return ""
			}
			return tt.In(opt.Location).Format("Mon 2 Jan, 15:04")
		},
		"num": humanNum,
		"pct": func(a, b int) int {
			if b <= 0 {
				return 0
			}
			return min(100, a*100/b)
		},
		"sub": func(a, b int) int { return a - b },
		"mb": func(n int64) string {
			if n < 1<<20 {
				return fmt.Sprintf("%.0f KB", float64(n)/(1<<10))
			}
			if n < 10<<20 {
				return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
			}
			return fmt.Sprintf("%.0f MB", float64(n)/(1<<20))
		},
		"dur": func(ms int64) string {
			s := ms / 1000
			if s >= 3600 {
				return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
			}
			return fmt.Sprintf("%d:%02d", s/60, s%60)
		},
		"join": strings.Join,
		"choiceLabel": func(labels []string, i int) string {
			if i < len(labels) {
				return labels[i]
			}
			return ""
		},
	}
	tmpl, err := template.New("").Funcs(funcs).ParseFS(assets, "templates/*.html")
	if err != nil {
		return nil, err
	}
	h := &handler{opt: opt, tmpl: tmpl, mux: http.NewServeMux()}
	static, _ := fs.Sub(assets, "static")
	h.mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.FS(static))))
	h.mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { h.render(w, r, "home") })
	h.mux.HandleFunc("GET /{page}", func(w http.ResponseWriter, r *http.Request) { h.render(w, r, r.PathValue("page")) })
	// Detail pages: /content/{id} shows Content with the content-detail data and template.
	h.mux.HandleFunc("GET /content/{id}", func(w http.ResponseWriter, r *http.Request) { h.renderAs(w, r, "content", "content-detail") })
	return h.mux, nil
}

type view struct {
	Version    string
	Pages      []Page
	Page       Page
	Now        string
	Zone       string
	Status     []StatusItem
	Body       template.HTML // rendered page-<slug> template, if the page has one
	Notice     string
	NoticeHref string
}

func (h *handler) render(w http.ResponseWriter, r *http.Request, slug string) {
	h.renderAs(w, r, slug, slug)
}

// renderAs shows the page slug (navigation, title) with the data and
// template named tmplName.
func (h *handler) renderAs(w http.ResponseWriter, r *http.Request, slug, tmplName string) {
	var page *Page
	for i := range Pages {
		if Pages[i].Slug == slug {
			page = &Pages[i]
		}
	}
	if page == nil || page.Href != "" {
		http.NotFound(w, r)
		return
	}
	v := view{
		Version: h.opt.Version,
		Pages:   Pages,
		Page:    *page,
		Now:     h.opt.Clock.Now().In(h.opt.Location).Format("Mon 2 Jan, 15:04"),
		Zone:    h.opt.Location.String(),
	}
	if h.opt.Notice != nil {
		v.Notice, v.NoticeHref = h.opt.Notice(r.Context())
	}
	if slug == "home" && h.opt.Status != nil {
		v.Status = h.opt.Status(r.Context())
	}
	if get, ok := h.opt.Data[tmplName]; ok && h.tmpl.Lookup("page-"+tmplName+".html") != nil {
		data, err := get(r)
		if errors.Is(err, store.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			h.opt.Log.Error("page data", "page", tmplName, "err", err)
			http.Error(w, "could not load this page: "+err.Error(), http.StatusInternalServerError)
			return
		}
		var buf bytes.Buffer
		if err := h.tmpl.ExecuteTemplate(&buf, "page-"+tmplName+".html", data); err != nil {
			h.opt.Log.Error("render", "page", tmplName, "err", err)
			http.Error(w, "could not render this page", http.StatusInternalServerError)
			return
		}
		v.Body = template.HTML(buf.String())
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self'; img-src 'self' data: https:; connect-src 'self'; frame-ancestors 'none'")
	w.Header().Set("X-Frame-Options", "DENY")
	if err := h.tmpl.ExecuteTemplate(w, "layout.html", v); err != nil {
		h.opt.Log.Error("render", "page", slug, "err", err)
	}
}

// humanNum shortens big numbers: 1234 -> 1.2K, 3400000 -> 3.4M.
func humanNum(f float64) string {
	switch {
	case f >= 1e6:
		return fmt.Sprintf("%.1fM", f/1e6)
	case f >= 1e4:
		return fmt.Sprintf("%.0fK", f/1e3)
	case f >= 1e3:
		return fmt.Sprintf("%.1fK", f/1e3)
	}
	return fmt.Sprintf("%.0f", f)
}
