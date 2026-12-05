// Command antro is a local command post for publishing to social media accounts,
// built to be driven mainly by AI agents with a person supervising.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/EntropicEquanimity/antro/internal/app"
	"github.com/EntropicEquanimity/antro/internal/config"
	"github.com/EntropicEquanimity/antro/internal/launcher"
	"github.com/EntropicEquanimity/antro/internal/update"
	"github.com/EntropicEquanimity/antro/internal/version"
	_ "time/tzdata" // time zones work on Windows without a system tz database
)

const usage = `antro: local command post for your social accounts

Usage:
  antro [serve] [--config path] [--port n] [--no-browser]   run the server and dashboard (default)
  antro install [--config path] [--port n] [--no-startup] [--no-shortcut] [--no-open]
                                                           Windows: desktop shortcut + start at sign-in, then open
  antro uninstall                                          Windows: remove the shortcut and the start at sign-in
  antro open [--config path] [--port n]                    open the dashboard, starting antro first if needed
  antro stop [--config path] [--port n]                    stop the running antro gracefully
  antro restart [--config path] [--port n]                 stop antro, then start it again in the background
  antro rollback [--config path] [--port n]                undo the last self-update (previous build and database)
  antro restore [file name] [--config path]                put a database copy back (newest by default); antro must be stopped
  antro release-key                                        make a release signing key pair (one-time GitHub setup)
  antro version                                            print the version
  antro mcp                                                MCP server for agents (reads ANTRO_TOKEN and ANTRO_URL)
  antro agent add|list|token|revoke|delete [name]          manage agents and their tokens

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
	case "install":
		err = install(args)
	case "uninstall":
		err = uninstall()
	case "open":
		err = open(args)
	case "stop":
		err = stopCmd(args)
	case "restart":
		err = restartCmd(args)
	case "rollback":
		err = rollbackCmd(args)
	case "restore":
		err = restoreCmd(args)
	case "version":
		fmt.Println("antro", version.Version)
	case "release-key":
		err = releaseKey()
	case "mcp":
		err = mcpCmd(args)
	case "agent":
		err = agentCmd(args)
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

// common holds the flags every server-related command shares. passThrough
// rebuilds them so the shortcut and the Run key start antro the same way.
type common struct {
	cfgPath string
	port    int
}

func (c *common) bind(fs *flag.FlagSet) {
	fs.StringVar(&c.cfgPath, "config", "", "path to config.toml (default "+config.DefaultPath()+")")
	fs.IntVar(&c.port, "port", 0, "override server.port")
}

func (c common) load() (config.Config, error) {
	cfg, err := config.Load(c.cfgPath)
	if err != nil {
		return cfg, err
	}
	if c.port != 0 {
		cfg.Server.Port = c.port
		if err := cfg.Validate(); err != nil {
			return cfg, err
		}
	}
	launcher.SetDataDir(cfg.Data.Dir)
	return cfg, nil
}

func (c common) passThrough() []string {
	var a []string
	if c.cfgPath != "" {
		a = append(a, "--config", c.cfgPath)
	}
	if c.port != 0 {
		a = append(a, "--port", fmt.Sprint(c.port))
	}
	return a
}

func serve(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	var c common
	c.bind(fs)
	noBrowser := fs.Bool("no-browser", false, "don't open the dashboard on first start")
	background := fs.Bool("background", false, "run with no console window, logging only to the log file (used at sign-in and by the shortcut)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *background {
		launcher.HideConsole()
	}
	cfg, err := c.load()
	if err != nil {
		return err
	}
	// One copy per PC: if antro already answers, just show it.
	if launcher.Running(cfg.Server.Port) {
		if !*background {
			fmt.Println("antro is already running at", launcher.URL(cfg.Server.Port))
			if !*noBrowser {
				app.OpenBrowser(launcher.SignedInURL(cfg.Server.Port))
			}
		}
		return nil
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var logOut io.Writer = os.Stderr
	if *background {
		logOut = io.Discard
	}
	a, err := app.New(ctx, cfg, logOut)
	if err != nil {
		return err
	}
	defer a.Close()
	first := a.FirstRun(ctx)
	err = a.Serve(ctx, func() {
		if !*background {
			fmt.Printf("antro %s is running at %s (Ctrl+C to stop)\n", version.Version, a.URL())
		}
		if first && cfg.Server.OpenBrowser && !*noBrowser {
			app.OpenBrowser(a.SignedInURL())
		}
	})
	if a.RestartRequested() {
		// Let go of the database first; the new copy waits for the port.
		a.Close()
		if aerr := a.RunAfterStop(); aerr != nil {
			fmt.Fprintln(os.Stderr, "antro:", aerr)
			err = errors.Join(err, aerr)
		}
		if !*background {
			fmt.Println("Restarting antro in the background...")
		}
		if serr := launcher.StartDetached(launcher.BackgroundArgs(c.passThrough())...); serr != nil {
			return errors.Join(err, fmt.Errorf("restart: %w", serr))
		}
	}
	return err
}

// install sets antro up like a desktop app: start at sign-in plus a desktop
// shortcut, then starts it now and opens the dashboard.
func install(args []string) error {
	fs := flag.NewFlagSet("install", flag.ContinueOnError)
	var c common
	c.bind(fs)
	// The setup program (AntroSetup.exe) makes its own shortcuts and asks about start at
	// sign-in itself, so it turns the parts it handles off.
	noStartup := fs.Bool("no-startup", false, "do not set up start at sign-in")
	noShortcut := fs.Bool("no-shortcut", false, "do not create the desktop shortcut")
	noOpen := fs.Bool("no-open", false, "do not start antro or open the dashboard afterwards")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := c.load()
	if err != nil {
		return err
	}
	if !*noStartup {
		if err := launcher.InstallStartup(c.passThrough()); err != nil {
			return fmt.Errorf("start at sign-in: %w", err)
		}
		fmt.Println("antro will start in the background whenever you sign in to Windows.")
	}
	if !*noShortcut {
		lnk, err := launcher.CreateShortcut(c.passThrough())
		if err != nil {
			fmt.Fprintln(os.Stderr, "antro: could not create the desktop shortcut:", err)
		} else {
			fmt.Println("Desktop shortcut:", lnk)
		}
	}
	if *noOpen {
		return nil
	}
	fmt.Println("Starting antro now and opening the dashboard...")
	return launcher.Open(cfg.Server.Port, c.passThrough(), app.OpenBrowser)
}

// uninstall removes the shortcut and start at sign-in. It leaves your data and
// any running copy alone.
func uninstall() error {
	if err := launcher.UninstallStartup(); err != nil {
		return err
	}
	launcher.RemoveShortcut()
	fmt.Println("antro will no longer start at sign-in, and the desktop shortcut is gone. Your data is untouched.")
	return nil
}

// open is what the desktop shortcut runs.
func open(args []string) error {
	fs := flag.NewFlagSet("open", flag.ContinueOnError)
	var c common
	c.bind(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := c.load()
	if err != nil {
		return err
	}
	return launcher.Open(cfg.Server.Port, c.passThrough(), app.OpenBrowser)
}

// stopCmd stops the running antro the same way the dashboard's Quit button does.
func stopCmd(args []string) error {
	_, cfg, err := parseCommon("stop", args)
	if err != nil {
		return err
	}
	if !launcher.Running(cfg.Server.Port) {
		fmt.Println("antro isn't running.")
		return nil
	}
	fmt.Println("Stopping antro (uploads in progress save their place)...")
	if _, err := launcher.Stop(cfg.Server.Port); err != nil {
		return err
	}
	fmt.Println("antro has stopped. Start it again with the desktop shortcut or \"antro open\".")
	return nil
}

// restartCmd stops antro if it runs, then starts it again in the background.
// Use it after replacing antro.exe with a new build.
func restartCmd(args []string) error {
	c, cfg, err := parseCommon("restart", args)
	if err != nil {
		return err
	}
	fmt.Println("Restarting antro...")
	if _, err := launcher.Stop(cfg.Server.Port); err != nil {
		return err
	}
	if err := launcher.Start(cfg.Server.Port, c.passThrough()); err != nil {
		return err
	}
	fmt.Println("antro is running again at", launcher.URL(cfg.Server.Port))
	return nil
}

func parseCommon(name string, args []string) (common, config.Config, error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	var c common
	c.bind(fs)
	if err := fs.Parse(args); err != nil {
		return c, config.Config{}, err
	}
	cfg, err := c.load()
	return c, cfg, err
}

// rollbackCmd undoes the last self-update: stops antro, puts the previous
// build and the pre-update database back, and starts it again.
func rollbackCmd(args []string) error {
	c, cfg, err := parseCommon("rollback", args)
	if err != nil {
		return err
	}
	if _, err := launcher.Stop(cfg.Server.Port); err != nil {
		return err
	}
	exe, err := launcher.Exe()
	if err != nil {
		return err
	}
	step, err := update.RollbackOffline(cfg.Data.Dir, filepath.Join(cfg.Data.Dir, "antro.db"), update.Files{Exe: exe}, time.Now())
	if err != nil {
		return err
	}
	fmt.Printf("Rolled back from %s to %s.\n", step.To, step.From)
	if err := launcher.Start(cfg.Server.Port, c.passThrough()); err != nil {
		return err
	}
	fmt.Println("antro is running again at", launcher.URL(cfg.Server.Port))
	return nil
}

// releaseKey prints a new signing key pair for the release workflow. It is
// shown once and stored nowhere.
func releaseKey() error {
	seed, pub, err := update.GenerateKey()
	if err != nil {
		return err
	}
	fmt.Println("Add these in GitHub: repo antro → Settings → Secrets and variables → Actions.")
	fmt.Println()
	fmt.Println("Secrets tab → New repository secret, name SIGNING_KEY, value:")
	fmt.Println(seed)
	fmt.Println()
	fmt.Println("Variables tab → New repository variable, name RELEASE_PUBKEY, value:")
	fmt.Println(pub)
	fmt.Println()
	fmt.Println("Keep SIGNING_KEY secret. This window is the only copy; close it when done.")
	return nil
}
