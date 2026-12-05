// Package mcp is `antro mcp`: a stdio Model Context Protocol server that
// turns tool calls into antro HTTP API calls made with an agent token
// (docs/SPEC.md §12). It holds no logic of its own, so the API stays the
// single source of truth, and it deliberately has no approve or publish
// tool: releases happen only through the person or an autonomy rule.
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Server answers MCP requests on one connection.
type Server struct {
	BaseURL string // e.g. http://127.0.0.1:7373
	Token   string
	Version string
	HTTP    *http.Client
}

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type response struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

// Serve reads newline-delimited JSON-RPC messages from in and writes
// replies to out until in closes.
func (s *Server) Serve(ctx context.Context, in io.Reader, out io.Writer) error {
	if s.HTTP == nil {
		s.HTTP = &http.Client{Timeout: 60 * time.Second}
	}
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 1<<20), 8<<20)
	enc := json.NewEncoder(out)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var req request
		if err := json.Unmarshal(line, &req); err != nil {
			_ = enc.Encode(response{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcError{-32700, "parse error"}})
			continue
		}
		if len(req.ID) == 0 { // a notification: no reply
			continue
		}
		res, rerr := s.handle(ctx, req)
		resp := response{JSONRPC: "2.0", ID: req.ID, Result: res, Error: rerr}
		if rerr != nil {
			resp.Result = nil
		}
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
	return sc.Err()
}

func (s *Server) handle(ctx context.Context, req request) (any, *rpcError) {
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		if p.ProtocolVersion == "" {
			p.ProtocolVersion = "2025-06-18"
		}
		return map[string]any{
			"protocolVersion": p.ProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "antro", "version": s.Version},
			"instructions": "antro publishes videos to the person's social accounts. You can draft, validate and submit posts; " +
				"the person's release rules decide what happens next, and you can never approve or publish. " +
				"Check get_rules before planning, read get_feedback for vetoes, and log_activity so the person sees what you are doing.",
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		list := make([]map[string]any, 0, len(tools))
		for _, t := range tools {
			list = append(list, map[string]any{"name": t.Name, "description": t.Description, "inputSchema": t.Schema})
		}
		return map[string]any{"tools": list}, nil
	case "tools/call":
		var p struct {
			Name string          `json:"name"`
			Args json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil, &rpcError{-32602, "bad params"}
		}
		for _, t := range tools {
			if t.Name == p.Name {
				args := map[string]any{}
				if len(p.Args) > 0 && string(p.Args) != "null" {
					if err := json.Unmarshal(p.Args, &args); err != nil {
						return nil, &rpcError{-32602, "arguments must be an object"}
					}
				}
				out, err := t.Run(ctx, s, args)
				if err != nil {
					return toolResult(err.Error(), true), nil
				}
				b, _ := json.MarshalIndent(out, "", "  ")
				return toolResult(string(b), false), nil
			}
		}
		return nil, &rpcError{-32602, "unknown tool " + p.Name}
	}
	return nil, &rpcError{-32601, "method not found: " + req.Method}
}

func toolResult(text string, isErr bool) map[string]any {
	return map[string]any{"content": []map[string]any{{"type": "text", "text": text}}, "isError": isErr}
}

// call makes one API call and returns the decoded JSON body. An API error
// becomes a Go error whose text the agent reads, with antro's own code.
func (s *Server) call(ctx context.Context, method, path string, query url.Values, body any) (any, error) {
	u := strings.TrimRight(s.BaseURL, "/") + "/api/v1" + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+s.Token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := s.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("antro isn't answering at %s (is it running?): %w", s.BaseURL, err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	var out any
	if len(bytes.TrimSpace(data)) > 0 {
		if err := json.Unmarshal(data, &out); err != nil {
			return nil, fmt.Errorf("antro answered with something that is not JSON (HTTP %d)", res.StatusCode)
		}
	}
	if res.StatusCode >= 300 {
		var e struct {
			Error struct {
				Code, Message string
				Details       any
			}
		}
		_ = json.Unmarshal(data, &e)
		if e.Error.Code == "" {
			return nil, fmt.Errorf("antro answered HTTP %d", res.StatusCode)
		}
		msg := fmt.Sprintf("%s: %s", e.Error.Code, e.Error.Message)
		if e.Error.Details != nil {
			d, _ := json.Marshal(e.Error.Details)
			msg += " " + string(d)
		}
		return nil, errors.New(msg)
	}
	return out, nil
}
