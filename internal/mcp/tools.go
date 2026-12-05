package mcp

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// Tool is one MCP tool: a schema for the agent and a function that makes
// one or two API calls.
type Tool struct {
	Name, Description string
	Schema            map[string]any
	Run               func(ctx context.Context, s *Server, args map[string]any) (any, error)
}

func obj(required []string, props map[string]any) map[string]any {
	m := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		m["required"] = required
	}
	return m
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }

func strList(desc string) map[string]any {
	return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": desc}
}

func getStr(a map[string]any, k string) string {
	switch v := a[k].(type) {
	case string:
		return v
	case float64: // a number where text is expected, e.g. days: 28
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return ""
}

func need(a map[string]any, k string) (string, error) {
	if s := strings.TrimSpace(getStr(a, k)); s != "" {
		return s, nil
	}
	return "", fmt.Errorf("%s is required", k)
}

func query(a map[string]any, keys ...string) url.Values {
	q := url.Values{}
	for _, k := range keys {
		if s := getStr(a, k); s != "" {
			q.Set(k, s)
		}
	}
	return q
}

// pick copies the named keys that are present.
func pick(a map[string]any, keys ...string) map[string]any {
	out := map[string]any{}
	for _, k := range keys {
		if v, ok := a[k]; ok {
			out[k] = v
		}
	}
	return out
}

var mediaProp = map[string]any{"type": "array", "description": "Files on this PC, inside the allowed folders. role: main (default), thumbnail or carousel_slide.",
	"items": obj([]string{"path"}, map[string]any{"path": str("absolute path"), "role": str("main | thumbnail | carousel_slide")})}

var postProps = map[string]any{
	"account_id": str("target account id from list_accounts"),
	"title":      str("overrides the item title for this account"),
	"caption":    str("overrides the item description for this account"),
	"settings":   map[string]any{"type": "object", "description": "platform fields from the platform's capabilities, e.g. made_for_kids, privacy"},
	"release_at": str("when to release: RFC 3339, or 2026-12-24T18:00 in the person's time zone; empty = on approval"),
}

var tools = []Tool{
	{"list_accounts", "Accounts by brand with status, capabilities and headline stats.", obj(nil, map[string]any{}),
		func(ctx context.Context, s *Server, _ map[string]any) (any, error) {
			return s.call(ctx, "GET", "/accounts", nil, nil)
		}},
	{"get_overview", "Cross-account summary: accounts, what awaits approval, failures and upcoming releases.", obj(nil, map[string]any{}),
		func(ctx context.Context, s *Server, _ map[string]any) (any, error) {
			return s.call(ctx, "GET", "/overview", nil, nil)
		}},
	{"get_account_stats", "One account's numbers over a period: followers (and change), views, likes, comments, daily series and its posts' numbers. X and TikTok numbers are the ones the person typed in.",
		obj([]string{"account_id"}, map[string]any{"account_id": str("account id"), "days": str("period in days, 1-365 (default 28)")}),
		func(ctx context.Context, s *Server, a map[string]any) (any, error) {
			id, err := need(a, "account_id")
			if err != nil {
				return nil, err
			}
			return s.call(ctx, "GET", "/accounts/"+url.PathEscape(id)+"/stats", query(a, "days"), nil)
		}},
	{"get_analytics", "Analytics for everything, one brand or one account: totals, followers and daily views series, per-platform breakdown and top posts. Use it to learn what worked before planning new posts.",
		obj(nil, map[string]any{"brand": str("brand id"), "account": str("account id"), "days": str("period in days, 1-365 (default 28)")}),
		func(ctx context.Context, s *Server, a map[string]any) (any, error) {
			return s.call(ctx, "GET", "/analytics", query(a, "brand", "account", "days"), nil)
		}},
	{"list_content", "Browse content items and their posts.", obj(nil, map[string]any{"kind": str("long | short | carousel"), "brand": str("brand id"), "state": str("post state"), "q": str("search text")}),
		func(ctx context.Context, s *Server, a map[string]any) (any, error) {
			return s.call(ctx, "GET", "/content", query(a, "kind", "brand", "state", "q"), nil)
		}},
	{"get_content", "One content item with its media and posts.", obj([]string{"content_id"}, map[string]any{"content_id": str("content item id")}),
		func(ctx context.Context, s *Server, a map[string]any) (any, error) {
			id, err := need(a, "content_id")
			if err != nil {
				return nil, err
			}
			return s.call(ctx, "GET", "/content/"+url.PathEscape(id), nil, nil)
		}},
	{"list_posts", "Posts by state, account or date (upcoming, published, failed...). state may list several, comma separated.",
		obj(nil, map[string]any{"state": str("e.g. veto_window,awaiting_approval"), "account": str("account id"), "from": str("release time from"), "to": str("release time to")}),
		func(ctx context.Context, s *Server, a map[string]any) (any, error) {
			return s.call(ctx, "GET", "/posts", query(a, "state", "account", "from", "to"), nil)
		}},
	{"manual_queue", "Posts for X and TikTok that antro prepared and the person has not yet posted by hand (waiting), and the ones they logged recently (logged, with the link and any numbers they entered). Read-only: only the person marks a post as posted.",
		obj(nil, map[string]any{}),
		func(ctx context.Context, s *Server, a map[string]any) (any, error) {
			return s.call(ctx, "GET", "/manual", nil, nil)
		}},
	{"create_draft", "Create a content item with media and one draft post per target account, in one call; nothing is kept if any part fails. The result lists each post's validation problems. Drafts are invisible to the public until you submit and the rules or the person approve.",
		obj([]string{"kind", "title"}, map[string]any{
			"kind": str("long | short | carousel"), "title": str("item title"), "description": str("item description or caption"),
			"tags": strList("tags without #"), "brand_id": str("brand id"), "source_ref": str("where it came from, e.g. studio:<project id>"),
			"rationale": str("why this post, shown to the person (saved as the item's notes)"),
			"media":     mediaProp,
			"posts":     map[string]any{"type": "array", "items": obj([]string{"account_id"}, postProps)},
		}),
		func(ctx context.Context, s *Server, a map[string]any) (any, error) {
			body := pick(a, "kind", "title", "description", "tags", "brand_id", "source_ref", "media", "posts")
			if r := getStr(a, "rationale"); r != "" {
				body["notes"] = r
			}
			return s.call(ctx, "POST", "/content", nil, body)
		}},
	{"update_draft", "Edit a draft item (content_id: title, description, tags, kind, notes) and/or one draft post (post_id: title, caption, settings, release_at). Only drafts and vetoed posts can change; withdraw a submitted post first.",
		obj(nil, map[string]any{
			"content_id": str("item to edit"), "post_id": str("post to edit"),
			"title": str("new title"), "description": str("item description"), "tags": strList("tags"), "kind": str("long | short | carousel"),
			"notes": str("item notes"), "caption": str("post caption"), "settings": map[string]any{"type": "object"}, "release_at": str("release time"),
		}),
		func(ctx context.Context, s *Server, a map[string]any) (any, error) {
			cid, pid := getStr(a, "content_id"), getStr(a, "post_id")
			if cid == "" && pid == "" {
				return nil, fmt.Errorf("give content_id, post_id or both")
			}
			out := map[string]any{}
			if cid != "" {
				r, err := s.call(ctx, "PATCH", "/content/"+url.PathEscape(cid), nil, pick(a, "title", "description", "tags", "kind", "notes"))
				if err != nil {
					return nil, err
				}
				out["content"] = r
			}
			if pid != "" {
				body := pick(a, "title", "caption", "settings", "release_at")
				if cid != "" { // the title belongs to the item when both are given
					delete(body, "title")
				}
				r, err := s.call(ctx, "PATCH", "/posts/"+url.PathEscape(pid), nil, body)
				if err != nil {
					return nil, err
				}
				out["post"] = r
			}
			return out, nil
		}},
	{"validate_draft", "Run the platform's checks on a draft post and list problems to fix.", obj([]string{"post_id"}, map[string]any{"post_id": str("post id")}),
		func(ctx context.Context, s *Server, a map[string]any) (any, error) {
			id, err := need(a, "post_id")
			if err != nil {
				return nil, err
			}
			return s.call(ctx, "POST", "/posts/"+url.PathEscape(id)+"/validate", nil, nil)
		}},
	{"submit_for_release", "Submit draft posts for release. The account's rule decides: awaiting_approval (the person decides), veto_window (releases automatically at auto_approve_at unless the person vetoes), or refused (agents off, paused). Each post gets its own result.",
		obj([]string{"post_ids"}, map[string]any{"post_ids": strList("draft post ids"), "rationale": str("why this should go out; shown to the person")}),
		func(ctx context.Context, s *Server, a map[string]any) (any, error) {
			ids, _ := a["post_ids"].([]any)
			if len(ids) == 0 {
				return nil, fmt.Errorf("post_ids is required")
			}
			results := make([]any, 0, len(ids))
			for _, v := range ids {
				id, _ := v.(string)
				r, err := s.call(ctx, "POST", "/posts/"+url.PathEscape(id)+"/submit", nil, map[string]any{"rationale": getStr(a, "rationale")})
				if err != nil {
					results = append(results, map[string]any{"post_id": id, "error": err.Error()})
					continue
				}
				results = append(results, r)
			}
			return map[string]any{"results": results}, nil
		}},
	{"withdraw", "Take back your own submission before the person approves it; it returns to draft.", obj([]string{"post_id"}, map[string]any{"post_id": str("post id")}),
		func(ctx context.Context, s *Server, a map[string]any) (any, error) {
			id, err := need(a, "post_id")
			if err != nil {
				return nil, err
			}
			return s.call(ctx, "POST", "/posts/"+url.PathEscape(id)+"/withdraw", nil, nil)
		}},
	{"get_rules", "The release rule for each account (ask / auto with veto window / off), the daily cap, and the guardrails (paused, minimum veto window, quiet hours). Read it before planning what to submit.", obj(nil, map[string]any{}),
		func(ctx context.Context, s *Server, _ map[string]any) (any, error) {
			return s.call(ctx, "GET", "/rules", nil, nil)
		}},
	{"get_feedback", "Vetoes, approvals and the person's notes on posts you submitted, newest first. Learn from them.", obj(nil, map[string]any{"limit": map[string]any{"type": "integer"}}),
		func(ctx context.Context, s *Server, a map[string]any) (any, error) {
			q := url.Values{}
			if n, ok := a["limit"].(float64); ok && n > 0 {
				q.Set("limit", fmt.Sprint(int(n)))
			}
			return s.call(ctx, "GET", "/feedback", q, nil)
		}},
	{"list_briefs", "Work the person asked for. Default: open, claimed and drafted briefs.", obj(nil, map[string]any{"state": str("open | claimed | drafted | done | dropped, comma separated")}),
		func(ctx context.Context, s *Server, a map[string]any) (any, error) {
			return s.call(ctx, "GET", "/briefs", query(a, "state"), nil)
		}},
	{"claim_brief", "Take an open brief so no other agent works on it.", obj([]string{"brief_id"}, map[string]any{"brief_id": str("brief id")}),
		func(ctx context.Context, s *Server, a map[string]any) (any, error) {
			id, err := need(a, "brief_id")
			if err != nil {
				return nil, err
			}
			return s.call(ctx, "POST", "/briefs/"+url.PathEscape(id)+"/claim", nil, nil)
		}},
	{"update_brief", "Report on a brief you claimed: link the draft (item_id), set state (drafted, done, or open to give it back) and add notes.",
		obj([]string{"brief_id"}, map[string]any{"brief_id": str("brief id"), "state": str("claimed | drafted | done | open"), "item_id": str("content item made for it"), "notes": str("notes for the person")}),
		func(ctx context.Context, s *Server, a map[string]any) (any, error) {
			id, err := need(a, "brief_id")
			if err != nil {
				return nil, err
			}
			return s.call(ctx, "PATCH", "/briefs/"+url.PathEscape(id), nil, pick(a, "state", "item_id", "notes"))
		}},
	{"log_activity", "Tell the person what you are doing now; it shows live on the dashboard. Pass an empty task when you are done.",
		obj(nil, map[string]any{"task": str("short present-tense task, e.g. cutting video for brief X; empty = idle"), "message": str("optional longer note for the log")}),
		func(ctx context.Context, s *Server, a map[string]any) (any, error) {
			return s.call(ctx, "POST", "/activity", nil, pick(a, "task", "message"))
		}},
	{"get_usage", "Platform API quota left today (YouTube uploads and API units).", obj(nil, map[string]any{}),
		func(ctx context.Context, s *Server, _ map[string]any) (any, error) {
			return s.call(ctx, "GET", "/usage", nil, nil)
		}},
}

// ToolNames lists the tools, for tests and docs.
func ToolNames() []string {
	out := make([]string, 0, len(tools))
	for _, t := range tools {
		out = append(out, t.Name)
	}
	return out
}
