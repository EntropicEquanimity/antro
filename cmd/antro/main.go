// Command antro is a local command post for publishing to social media accounts,
// built to be driven mainly by AI agents with a person supervising.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/EntropicEquanimity/antro/internal/app"
	"github.com/EntropicEquanimity/antro/internal/config"
	"github.com/EntropicEquanimity/antro/internal/version"
	_ "time/tzdata" // time zones work on Windows without a system tz database
)

const usage = `antro: local command post for your social accounts

Usage:
  antro [serve] [--config path] [--port n] [--no-browser]   run the server and dashboard (default)
  antro version                                            print the version
  antro mcp                                                MCP server for agents (arrives in M6)

Config file: %s
`

func main() {
	cmd := "serve"
	args := os.Args[1:]
	if len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		cmd, args = args[0], args[1:]
	}
	var err error
	switch cmd {
	case "serve":
		err = serve(args)
	case "version":
		fmt.Println("antro", version.Version)
	case "mcp":
		err = fmt.Errorf("the MCP server arrives in milestone M6")
	case "help", "-h", "--help":
		fmt.Printf(usage, config.DefaultPath())
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n"+usage, cmd, config.DefaultPath())
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "antro:", err)
		os.Exit(1)
	}
}

func serve(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "path to config.toml (default "+config.DefaultPath()+")")
	port := fs.Int("port", 0, "override server.port")
	noBrowser := fs.Bool("no-browser", false, "don't open the dashboard on first start")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	if *port != 0 {
		cfg.Server.Port = *port
		if err := cfg.Validate(); err != nil {
			return err
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	a, err := app.New(ctx, cfg, os.Stderr)
	if err != nil {
		return err
	}
	defer a.Close()
	first := a.FirstRun(ctx)
	return a.Serve(ctx, func() {
		fmt.Printf("antro %s is running at %s (Ctrl+C to stop)\n", version.Version, a.URL())
		if first && cfg.Server.OpenBrowser && !*noBrowser {
			app.OpenBrowser(a.URL())
		}
	})
}
