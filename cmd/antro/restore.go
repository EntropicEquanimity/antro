package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/EntropicEquanimity/antro/internal/backup"
	"github.com/EntropicEquanimity/antro/internal/launcher"
	"github.com/EntropicEquanimity/antro/internal/update"
)

// restoreCmd puts a database copy back: `antro restore` takes the newest,
// `antro restore <file name>` a named one. antro must be stopped. The
// database it replaces is kept as backups\before-restore.db.
func restoreCmd(args []string) error {
	fs := flag.NewFlagSet("restore", flag.ContinueOnError)
	var c common
	c.bind(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := c.load()
	if err != nil {
		return err
	}
	if launcher.Running(cfg.Server.Port) {
		return fmt.Errorf("antro is running: close it first (antro stop), then run this again")
	}
	dir := filepath.Join(cfg.Data.Dir, "backups")
	list := (&backup.Service{Dir: dir}).List()
	var pick *backup.Item
	if name := fs.Arg(0); name != "" {
		name = filepath.Base(name) // a name from the list, never a path elsewhere
		for i := range list {
			if strings.EqualFold(list[i].Name, name) {
				pick = &list[i]
			}
		}
		if pick == nil {
			return fmt.Errorf("no copy named %q in %s (Settings → Backups lists them)", name, dir)
		}
	} else {
		for i := range list {
			if list[i].Name != "before-restore.db" {
				pick = &list[i]
				break
			}
		}
		if pick == nil {
			return fmt.Errorf("no copies in %s yet", dir)
		}
	}
	db := filepath.Join(cfg.Data.Dir, "antro.db")
	if _, err := os.Stat(db); err == nil {
		if err := update.RestoreDatabase(db, filepath.Join(dir, "before-restore.db")); err != nil {
			return fmt.Errorf("keeping the current database: %w", err)
		}
	}
	if err := update.RestoreDatabase(pick.Path, db); err != nil {
		return err
	}
	fmt.Printf("Restored %s (%s). The database it replaced is %s.\nStart antro again from its shortcut.\n",
		pick.Name, pick.At.Local().Format("2 Jan 2006 15:04"), filepath.Join(dir, "before-restore.db"))
	return nil
}
