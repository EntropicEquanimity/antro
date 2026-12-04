package update

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// Files names the executables involved in an update, all next to antro.exe.
// Windows lets a running exe be renamed but not overwritten, so installing is
// rename-the-old, move-in-the-new.
type Files struct{ Exe string }

func (f Files) sibling(name string) string { return filepath.Join(filepath.Dir(f.Exe), name) }

// New is where a downloaded build waits until it is installed.
func (f Files) New() string { return f.sibling("antro.new.exe") }

// Old is the previous build, kept for rollback.
func (f Files) Old() string { return f.sibling("antro.old.exe") }

// Bad is a build that was rolled back, removed on the next start.
func (f Files) Bad() string { return f.sibling("antro.bad.exe") }

// Swap puts New in place of Exe and keeps the current exe as Old.
func (f Files) Swap() error {
	if _, err := os.Stat(f.New()); err != nil {
		return fmt.Errorf("no downloaded build to install: %w", err)
	}
	_ = os.Remove(f.Old())
	if err := os.Rename(f.Exe, f.Old()); err != nil {
		return fmt.Errorf("keeping the current build: %w", err)
	}
	if err := os.Rename(f.New(), f.Exe); err != nil {
		_ = os.Rename(f.Old(), f.Exe) // put things back
		return fmt.Errorf("installing the new build: %w", err)
	}
	return nil
}

// Restore puts Old back in place of Exe; the current exe becomes Bad.
func (f Files) Restore() error {
	if _, err := os.Stat(f.Old()); err != nil {
		return errors.New("there is no previous build to go back to")
	}
	_ = os.Remove(f.Bad())
	if err := os.Rename(f.Exe, f.Bad()); err != nil {
		return fmt.Errorf("moving the current build aside: %w", err)
	}
	if err := os.Rename(f.Old(), f.Exe); err != nil {
		_ = os.Rename(f.Bad(), f.Exe)
		return fmt.Errorf("restoring the previous build: %w", err)
	}
	return nil
}

// State is kept in a small JSON file in the data folder rather than the
// database, because a rollback replaces the database.
type State struct {
	// Pending is set just before swapping, so the new copy can confirm it.
	Pending *Step `json:"pending,omitempty"`
	// Rollback is what "Roll back" would undo, while the old exe is kept.
	Rollback *Step         `json:"rollback,omitempty"`
	History  []HistoryItem `json:"history,omitempty"`
	// Skip is a version that was rolled back; Auto mode won't install it
	// again, only "Install now" will.
	Skip string `json:"skip,omitempty"`
}

// Step is one move between versions.
type Step struct {
	From   string    `json:"from"`
	To     string    `json:"to"`
	Backup string    `json:"backup"` // database copy taken before the update
	At     time.Time `json:"at"`
}

// HistoryItem is one line in Settings → Updates.
type HistoryItem struct {
	At   time.Time `json:"at"`
	Kind string    `json:"kind"` // updated, rolled back, failed
	From string    `json:"from"`
	To   string    `json:"to"`
	Note string    `json:"note,omitempty"`
}

// StatePath is the state file in dataDir.
func StatePath(dataDir string) string { return filepath.Join(dataDir, "update-state.json") }

// LoadState reads the state file; a missing file is an empty state.
func LoadState(dataDir string) (State, error) {
	var s State
	b, err := os.ReadFile(StatePath(dataDir))
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	return s, json.Unmarshal(b, &s)
}

// Save writes the state file atomically.
func (s State) Save(dataDir string) error {
	if len(s.History) > 30 {
		s.History = s.History[len(s.History)-30:]
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := StatePath(dataDir) + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, StatePath(dataDir))
}

// RestoreDatabase copies backup over the database at db. antro must not have
// the database open.
func RestoreDatabase(backup, db string) error {
	in, err := os.Open(backup)
	if err != nil {
		return fmt.Errorf("database backup: %w", err)
	}
	defer in.Close()
	tmp := db + ".restore"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	_ = os.Remove(db + "-wal")
	_ = os.Remove(db + "-shm")
	return os.Rename(tmp, db)
}

// RollbackOffline undoes the last update while antro is stopped: the old exe
// and the pre-update database go back in place. The CLI and the dashboard's
// Roll back button both end up here.
func RollbackOffline(dataDir, dbPath string, f Files, now time.Time) (Step, error) {
	st, err := LoadState(dataDir)
	if err != nil {
		return Step{}, err
	}
	if st.Rollback == nil {
		return Step{}, errors.New("there is no update to roll back")
	}
	rb := *st.Rollback
	if err := f.Restore(); err != nil {
		return rb, err
	}
	note := ""
	if rb.Backup != "" {
		if err := RestoreDatabase(rb.Backup, dbPath); err != nil {
			note = "the database was not restored: " + err.Error()
		}
	}
	st.Rollback = nil
	st.Pending = nil
	st.Skip = rb.To
	st.History = append(st.History, HistoryItem{At: now, Kind: "rolled back", From: rb.To, To: rb.From, Note: note})
	return rb, st.Save(dataDir)
}
