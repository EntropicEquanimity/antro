package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/EntropicEquanimity/antro/internal/mcp"
)

type handlerTransport struct{ h http.Handler }

func (t handlerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	t.h.ServeHTTP(w, r)
	return w.Result(), nil
}

// rpc sends one MCP request and returns the decoded reply.
func rpc(t *testing.T, s *mcp.Server, lines ...string) []map[string]any {
	t.Helper()
	var out bytes.Buffer
	if err := s.Serve(t.Context(), strings.NewReader(strings.Join(lines, "\n")+"\n"), &out); err != nil {
		t.Fatal(err)
	}
	var res []map[string]any
	dec := json.NewDecoder(&out)
	for dec.More() {
		var m map[string]any
		if err := dec.Decode(&m); err != nil {
			t.Fatal(err)
		}
		res = append(res, m)
	}
	return res
}

func toolText(t *testing.T, m map[string]any) (string, bool) {
	t.Helper()
	r, ok := m["result"].(map[string]any)
	if !ok {
		t.Fatalf("no result: %v", m)
	}
	c := r["content"].([]any)[0].(map[string]any)["text"].(string)
	isErr, _ := r["isError"].(bool)
	return c, isErr
}

func TestMCPEndToEnd(t *testing.T) {
	e := newAgentEnv(t)
	w := e.h("", "POST", "/api/v1/agents", `{"name":"publisher"}`)
	var c struct{ Token string }
	decode(t, w, &c)
	s := &mcp.Server{BaseURL: "http://127.0.0.1:7373", Token: c.Token, Version: "test", HTTP: &http.Client{Transport: handlerTransport{New(e.d)}}}

	// No approve or publish tool exists.
	for _, n := range mcp.ToolNames() {
		for _, bad := range []string{"approve", "publish", "veto", "confirm", "cancel", "delete"} {
			if strings.Contains(n, bad) {
				t.Errorf("tool %q must not exist", n)
			}
		}
	}
	res := rpc(t, s,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	if len(res) != 2 || res[0]["result"].(map[string]any)["protocolVersion"] != "2025-06-18" {
		t.Fatalf("initialize: %v", res)
	}
	if n := len(res[1]["result"].(map[string]any)["tools"].([]any)); n != len(mcp.ToolNames()) || n < 15 {
		t.Fatalf("tools/list: %d", n)
	}

	video := filepath.Join(e.dir, "short.mp4")
	os.WriteFile(video, []byte("v"), 0o600)
	args, _ := json.Marshal(map[string]any{"kind": "long", "title": "From MCP", "brand_id": "brand-b", "rationale": "series fit",
		"media": []map[string]string{{"path": video}},
		"posts": []map[string]any{{"account_id": "accB", "release_at": "2026-12-07T20:00", "settings": map[string]any{"made_for_kids": false}}}})
	res = rpc(t, s, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"create_draft","arguments":`+string(args)+`}}`)
	text, isErr := toolText(t, res[0])
	if isErr {
		t.Fatalf("create_draft: %s", text)
	}
	var item ItemView
	json.Unmarshal([]byte(text), &item)
	if len(item.Posts) != 1 || item.Notes != "series fit" {
		t.Fatalf("item: %s", text)
	}
	pid := item.Posts[0].ID
	res = rpc(t, s, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"submit_for_release","arguments":{"post_ids":["`+pid+`","nope"]}}}`)
	text, isErr = toolText(t, res[0])
	if isErr || !strings.Contains(text, "veto_window") || !strings.Contains(text, "auto_approve_at") || !strings.Contains(text, "not_found") && !strings.Contains(text, "error") {
		t.Fatalf("submit_for_release: %s", text)
	}
	// An API refusal reaches the agent as a tool error with antro's code.
	e.h("", "PUT", "/api/v1/guardrails", `{"paused":true}`)
	res = rpc(t, s, `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"log_activity","arguments":{"task":"x"}}}`)
	if text, isErr = toolText(t, res[0]); !isErr || !strings.Contains(text, "agents_paused") {
		t.Fatalf("paused: %v %s", isErr, text)
	}
	res = rpc(t, s, `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"approve_post","arguments":{}}}`)
	if res[0]["error"] == nil {
		t.Fatalf("approve_post should be unknown: %v", res[0])
	}
	// A wrong token is reported plainly.
	bad := &mcp.Server{BaseURL: s.BaseURL, Token: "antro_wrong", HTTP: s.HTTP}
	res = rpc(t, bad, `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"get_rules","arguments":{}}}`)
	if text, isErr = toolText(t, res[0]); !isErr || !strings.Contains(text, "invalid_token") {
		t.Fatalf("bad token: %s", text)
	}
}
