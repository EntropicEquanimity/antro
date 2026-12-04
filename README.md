# antro

Local command post for publishing to YouTube, Instagram and Facebook, with manual kits for X and TikTok. See [docs/SPEC.md](docs/SPEC.md).

Status: M0 (app shell) done. Next: M1 (YouTube).

## Prototype

`prototype/index.html` is a clickable mock of the agent-first dashboard (mock data, no platform calls): Home (approvals, veto countdowns, agent activity), Approvals, Activity, Briefs, Agents (release rules), plus content, calendar and manual posting. Double-click it to open in your browser. Use the "Demo controls" panel to skip time and turn the "PC" off.

## Build and run (M0)

Needs Go 1.26 or newer.

```powershell
cd D:\antro
go test ./...
go build -o antro.exe ./cmd/antro
.\antro.exe            # serves http://127.0.0.1:7373 and opens it on first start
.\antro.exe version
```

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
| `cmd/antro` | CLI entry point (`serve`, `version`, `mcp` later) |
| `internal/app` | Composition root: the only place that picks implementations and wires them |
| `internal/config` | Defaults + `config.toml` |
| `internal/clock` | Time source (real or fake, for scheduling tests) |
| `internal/events` | In-process event bus that features use to talk to each other |
| `internal/vault` | Secret encryption: DPAPI on Windows, key file elsewhere |
| `internal/store` | Storage interfaces; `store/sqlite` implements them with embedded migrations |
| `internal/platform` | Platform interface and registry; each platform becomes a subpackage |
| `internal/httpapi` | Local-only HTTP API (`/api/v1`) |
| `internal/web` | Embedded dashboard templates and styles |
