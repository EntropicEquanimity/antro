package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/EntropicEquanimity/antro/internal/launcher"
	"github.com/EntropicEquanimity/antro/internal/mcp"
	"github.com/EntropicEquanimity/antro/internal/version"
)

const defaultURL = "http://127.0.0.1:7373"

// mcpCmd runs the MCP server on stdin/stdout for an agent. Nothing else
// may be written to stdout.
func mcpCmd(args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
		return err
	}
	token := strings.TrimSpace(os.Getenv("ANTRO_TOKEN"))
	if token == "" {
		return errors.New("ANTRO_TOKEN is not set. Make a token on the Agents page (or with \"antro agent add <name>\") and put it in the MCP server's env")
	}
	base := os.Getenv("ANTRO_URL")
	if base == "" {
		base = defaultURL
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	s := &mcp.Server{BaseURL: base, Token: token, Version: version.Version}
	return s.Serve(ctx, os.Stdin, os.Stdout)
}

const agentUsage = `Usage:
  antro agent add <name> [--role text]   make an agent and print its token (shown once)
  antro agent list                       agents and their last activity
  antro agent token <name>               issue a new token; the old one stops working
  antro agent revoke <name>              stop an agent's token
  antro agent delete <name>              remove an agent
These talk to the running antro as you, the person.
`

// agentCmd manages agents from the command line, for people who prefer it to the Agents page.
func agentCmd(args []string) error {
	if len(args) == 0 {
		fmt.Print(agentUsage)
		return nil
	}
	sub, rest := args[0], args[1:]
	fs := flag.NewFlagSet("agent "+sub, flag.ContinueOnError)
	var c common
	c.bind(fs)
	role := fs.String("role", "", "what the agent does")
	// Allow the name before the flags: antro agent add publisher --role "posts videos".
	name := ""
	if len(rest) > 0 && rest[0] != "" && rest[0][0] != '-' {
		name, rest = rest[0], rest[1:]
	}
	if err := fs.Parse(rest); err != nil {
		return err
	}
	cfg, err := c.load()
	if err != nil {
		return err
	}
	if !launcher.Running(cfg.Server.Port) {
		return errors.New("antro isn't running; start it with \"antro open\" first")
	}
	base := launcher.URL(cfg.Server.Port)
	need := func() error {
		if name == "" {
			return fmt.Errorf("give the agent's name: antro agent %s <name>", sub)
		}
		return nil
	}
	switch sub {
	case "add":
		if err := need(); err != nil {
			return err
		}
		var out struct{ ID, Token string }
		if err := apiCall("POST", base+"/api/v1/agents", map[string]any{"name": name, "role": *role}, &out); err != nil {
			return err
		}
		printToken(out.ID, out.Token, base)
	case "token":
		if err := need(); err != nil {
			return err
		}
		var out struct{ ID, Token string }
		if err := apiCall("POST", base+"/api/v1/agents/"+name+"/token", nil, &out); err != nil {
			return err
		}
		printToken(out.ID, out.Token, base)
	case "revoke":
		if err := need(); err != nil {
			return err
		}
		if err := apiCall("POST", base+"/api/v1/agents/"+name+"/revoke", nil, nil); err != nil {
			return err
		}
		fmt.Println("Revoked. The agent's token no longer works.")
	case "delete":
		if err := need(); err != nil {
			return err
		}
		if err := apiCall("DELETE", base+"/api/v1/agents/"+name, nil, nil); err != nil {
			return err
		}
		fmt.Println("Deleted.")
	case "list":
		var out struct {
			Agents []struct {
				ID, Role, Status string
				CurrentTask      string `json:"current_task"`
				LastSeenAt       string `json:"last_seen_at"`
				ActiveTokens     int    `json:"active_tokens"`
			}
		}
		if err := apiCall("GET", base+"/api/v1/agents", nil, &out); err != nil {
			return err
		}
		if len(out.Agents) == 0 {
			fmt.Println("No agents yet. Make one with: antro agent add <name>")
		}
		for _, a := range out.Agents {
			seen := "never seen"
			if a.LastSeenAt != "" {
				seen = "last seen " + a.LastSeenAt
			}
			fmt.Printf("%-16s %-8s %s  tokens: %d  %s\n", a.ID, a.Status, seen, a.ActiveTokens, a.CurrentTask)
		}
	default:
		fmt.Print(agentUsage)
		return fmt.Errorf("unknown agent command %q", sub)
	}
	return nil
}

func printToken(name, token, base string) {
	fmt.Printf("Agent %q token (shown once, copy it now):\n\n  %s\n\n", name, token)
	fmt.Printf("Add antro to the agent's MCP servers, for example in .mcp.json:\n\n")
	cfg := map[string]any{"mcpServers": map[string]any{"antro": map[string]any{
		"command": "antro", "args": []string{"mcp"}, "env": map[string]string{"ANTRO_TOKEN": token, "ANTRO_URL": base}}}}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	fmt.Println(string(b))
	fmt.Println("\nUse the full path to antro.exe as \"command\" if antro isn't on PATH.")
}

func apiCall(method, url string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, rd)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	// With ANTRO_TOKEN set the command acts as that agent; otherwise as the person.
	if t := os.Getenv("ANTRO_TOKEN"); t != "" {
		req.Header.Set("Authorization", "Bearer "+t)
	} else {
		launcher.Authorize(req)
	}
	res, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	if res.StatusCode >= 300 {
		var e struct{ Error struct{ Message string } }
		if json.Unmarshal(data, &e) == nil && e.Error.Message != "" {
			return errors.New(e.Error.Message)
		}
		return fmt.Errorf("antro answered HTTP %d", res.StatusCode)
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}
