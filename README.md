# antro

Local command post for publishing to YouTube, Instagram and Facebook, with manual kits for X and TikTok. See [docs/SPEC.md](docs/SPEC.md).

Status: M0 (app shell) done. Next: M1 (YouTube).

## Prototype

`prototype/index.html` is a clickable mock of the agent-first dashboard (mock data, no platform calls): Home (approvals, veto countdowns, agent activity), Approvals, Activity, Briefs, Agents (release rules), plus content, calendar and manual posting. Double-click it to open in your browser. Use the "Demo controls" panel to skip time and turn the "PC" off.

## Install on Windows (desktop shortcut + start at sign-in)

```powershell
D:\antro\bin\antro.exe install
```

That puts an **antro** shortcut on your desktop, makes antro start in the background whenever you sign in to Windows (no console window), and opens the dashboard now. Double-click the shortcut any time to open the dashboard; it starts antro first if it isn't running. Only one copy ever runs. `antro.exe uninstall` removes the shortcut and the start at sign-in and leaves your data alone.

The shortcut and the sign-in entry point at wherever `antro.exe` was when you ran `install`, so rebuild into the same place (`bin\antro.exe`) when updating. To replace a running copy, stop it first (Task Manager, or Settings later), then rebuild.

## Build and run

Needs Go 1.26 or newer.

```powershell
cd D:\antro
go test ./...
go build -o bin\antro.exe ./cmd/antro
bin\antro.exe            # serves http://127.0.0.1:7373 in this console and opens it on first start
bin\antro.exe version
```

The app icon and version info are embedded through `cmd/antro/rsrc_windows_*.syso`. To change the icon, edit `winres/icon.png` (source art in `assets/antro.png`) and run `go run github.com/tc-hib/go-winres@latest make --in winres/winres.json --out cmd/antro/rsrc --arch amd64,arm64`.

Data lives in `%APPDATA%\antro` (database, logs). Settings can be overridden in `%APPDATA%\antro\config.toml`:

```toml
[server]
port = 7373
open_browser = true

[general]
time_zone = "Asia/Taipei"
```

Health check: `curl http://127.0.0.1:7373/api/v1/health`.

## Layout

| Path | What |
|---|---|
| `cmd/antro` | CLI entry point (`serve`, `install`, `uninstall`, `open`, `version`, `mcp` later) |
| `internal/launcher` | Windows desktop integration: shortcut, start at sign-in, single instance |
| `internal/app` | Composition root: the only place that picks implementations and wires them |
| `internal/config` | Defaults + `config.toml` |
| `internal/clock` | Time source (real or fake, for scheduling tests) |
| `internal/events` | In-process event bus that features use to talk to each other |
| `internal/vault` | Secret encryption: DPAPI on Windows, key file elsewhere |
| `internal/store` | Storage interfaces; `store/sqlite` implements them with embedded migrations |
| `internal/platform` | Platform interface and registry; each platform becomes a subpackage |
| `internal/httpapi` | Local-only HTTP API (`/api/v1`) |
| `internal/web` | Embedded dashboard templates and styles |
