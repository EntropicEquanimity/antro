# antro

Local command post for publishing to YouTube, Instagram and Facebook, with manual kits for X and TikTok. See [docs/SPEC.md](docs/SPEC.md).

Status: M0, M1 (YouTube), U1 (self-update) and M2 (content items, posts, Create wizard, Confirm, release worker), M6 (agents, MCP, release rules) M3 (Instagram and Facebook), M4 (X and TikTok kits), M5 (analytics) and M7 (polish) built. Next: M8 (optional Instagram relay).

## Prototype

`prototype/index.html` is a clickable mock of the agent-first dashboard (mock data, no platform calls): Home (approvals, veto countdowns, agent activity), Approvals, Activity, Briefs, Agents (release rules), plus content, calendar and manual posting. Double-click it to open in your browser. Use the "Demo controls" panel to skip time and turn the "PC" off.

## Install on Windows (desktop shortcut + start at sign-in)

**Most people:** download `AntroSetup.exe` from the newest release on this repo's [Releases page](https://github.com/EntropicEquanimity/antro/releases/latest) and open it. It needs no admin rights and no terminal; it installs antro (to `D:\antro` if it is already there, otherwise your user programs folder), adds Start menu and desktop icons, can start antro at sign-in, and opens the dashboard. Windows may say "Windows protected your PC" because the file is not code-signed: **More info**, then **Run anyway**. Uninstall from Windows Settings, Apps; your data in `%APPDATA%\antro` is kept. The plain-language guide for both apps is `docs/releases-README.md`, which the release workflow copies to the front page of the `antro-releases` repo (it also hosts the privacy and terms pages).

By hand (developers):

```powershell
D:\antro\bin\antro.exe install
```

That puts an **antro** shortcut on your desktop, makes antro start in the background whenever you sign in to Windows (no console window), and opens the dashboard now. Double-click the shortcut any time to open the dashboard; it starts antro first if it isn't running. Only one copy ever runs. `antro.exe uninstall` removes the shortcut and the start at sign-in and leaves your data alone.

The shortcut and the sign-in entry point at wherever `antro.exe` was when you ran `install`, so rebuild into the same place (`bin\antro.exe`) when updating. To replace a running copy, stop it first (**Quit** in the dashboard, or `antro stop`), then rebuild.

## Connect YouTube

1. In [Google Auth Platform](https://console.cloud.google.com/auth/overview), create a project with audience **External**, add your Google account as a **test user**, and create an OAuth client of type **Desktop app**. (Personal mode is simpler but only signs in as your own account, so it can't reach Brand Account channels.) In Testing, sign-ins last 7 days; **Publish app** removes that.
2. Enable **YouTube Data API v3** and **YouTube Analytics API** in that project (APIs & Services → Library).
3. Download the client JSON and either save it as `%APPDATA%\antro\google-client.json` (picked up on the next start) or paste it on the **Accounts** page.
4. On **Accounts**, press **Connect YouTube channel** under each brand and pick the channel in Google's chooser.
5. Try **Test upload** with a release time a few minutes ahead, turn the PC off, and check the video goes public.

## Connect Instagram and Facebook

Follow [docs/meta-setup.md](docs/meta-setup.md) (Pages, professional Instagram accounts, a Meta developer app, then paste the app ID and secret on **Accounts**). Instagram releases are held by antro, so the PC must be on from about 30 minutes before a scheduled Instagram post; Facebook schedules on its own servers.

## Setup guide, notifications, backups

Open **Setup guide** in the sidebar: it lists what is left to set up and turns each step green by itself. The bell in the top bar keeps every notice (failed releases, posts due on X or TikTok, accounts to reconnect) until you dismiss it; **Settings → Notifications** chooses which also pop up as Windows notifications and turns on a 9:00 summary. antro copies its database daily (newest 7 kept) to `%APPDATA%\antro\backups`; **Settings → Backups** lists them, and `antro restore` puts one back (antro stopped).

Only the dashboard (opened by the shortcut, which signs the browser in), the `antro` command and agents with a token can use antro. If a browser says "Open antro from its shortcut", double-click the shortcut or run `antro open`.

## Build and run

Needs Go 1.26 or newer.

```powershell
cd D:\antro
go test ./...
go build -o bin\antro.exe ./cmd/antro
bin\antro.exe            # serves http://127.0.0.1:7373 in this console and opens it on first start
bin\antro.exe version
```

The app icon and version info are embedded through `cmd/antro/rsrc_windows_*.syso`. To change the icon, replace `assets/logo-source.png` (the one source logo), run `python tools/brand/make-icons.py` (needs Pillow; it regenerates the dashboard logo, favicon, `winres/icon.png`, `assets/antro.png` and the installer `.ico`), then run `go run github.com/tc-hib/go-winres@latest make --in winres/winres.json --out cmd/antro/rsrc --arch amd64,arm64`.

Data lives in `%APPDATA%\antro` (database, logs). Settings can be overridden in `%APPDATA%\antro\config.toml`:

```toml
[server]
port = 7373
open_browser = true

[general]
time_zone = "Asia/Taipei"
```

Health check: `curl http://127.0.0.1:7373/api/v1/health`.

### Updates

antro updates itself from signed builds in this repo's releases (`EntropicEquanimity/antro`, tags like `v0.3.6`). No token is needed on the PC now that the repo is public; the optional token in Settings → Updates still works.

One-time GitHub setup (repo antro → Settings → Secrets and variables → Actions):
- Run `antro release-key` and add its two values: secret `SIGNING_KEY` and variable `RELEASE_PUBKEY`.
- Optional, temporary: `RELEASES_TOKEN`, a fine-grained token with **Contents: read and write** on `antro-releases`. While it is set, the workflow also copies each release there for older installs that still check that repo, and keeps that repo's front page current. Delete the secret and the two workflow steps once installs are on a newer version.

On the PC, in **Settings → Updates**, pick when to install: tell me (default: "Update ready" appears in the top bar and you click Install), automatically when idle, or off.

To release, open [Actions → release → Run workflow](https://github.com/EntropicEquanimity/antro/actions/workflows/release.yml), enter a version such as `v0.2.0`, and run it; the workflow makes the tag. Pushing a `v*` tag yourself works too. The release workflow tests, builds `antro.exe` and publishes it. antro checks a minute after it starts and then every 6 hours, or press **Check now**. Before installing it backs up the database; for 10 minutes after an update **Roll back** (or `antro rollback`) restores the previous version and database. Builds without a version tag (`dev`) never update themselves.

### Stop and restart

- In the dashboard, use **Restart** or **Quit** at the top right.
- From a terminal: `antro stop` or `antro restart` (run them from `D:\antro\bin`, or with the full path to `antro.exe`).
- To start antro again after quitting, double-click the desktop shortcut.
- To update to a new build: `antro stop`, replace `antro.exe`, then double-click the shortcut.

Stopping is safe for scheduled videos: YouTube publishes them on its own. Uploads in progress resume the next time antro starts.

## Layout

| Path | What |
|---|---|
| `cmd/antro` | CLI entry point (`serve`, `install`, `uninstall`, `open`, `stop`, `restart`, `rollback`, `version`, `mcp` later) |
| `internal/launcher` | Windows desktop integration: shortcut, start at sign-in, single instance |
| `internal/update` | Self-update: GitHub releases source, checksum + smoke test, swap and rollback |
| `internal/accounts` | Connecting accounts (generic OAuth flow), sealed tokens, sessions, stats sync |
| `internal/platform/youtube` | YouTube module: channel info, resumable upload, publishAt scheduling, thumbnails, stats |
| `internal/quota` | Per-platform daily quota buckets, checked before every API call |
| `internal/content` | Content items and the media library (files are copied in; drag-and-drop files are moved in) |
| `internal/posts` | Post lifecycle: drafts, Confirm, the release worker (uploads, retries, resume), cancel, retry, apply changes |
| `internal/uploads` | Helpers for uploads: tidying pasted paths, resumable upload state |
| `internal/id` | ULIDs |
| `internal/app` | Composition root: the only place that picks implementations and wires them |
| `internal/config` | Defaults + `config.toml` |
| `internal/clock` | Time source (real or fake, for scheduling tests) |
| `internal/events` | In-process event bus that features use to talk to each other |
| `internal/vault` | Secret encryption: DPAPI on Windows, key file elsewhere |
| `internal/store` | Storage interfaces; `store/sqlite` implements them with embedded migrations |
| `internal/platform` | Platform interface and registry; each platform becomes a subpackage |
| `internal/httpapi` | Local-only HTTP API (`/api/v1`) |
| `internal/web` | Embedded dashboard templates and styles |

## License

Copyright © 2026 Entropy. All rights reserved. Not licensed for commercial or public use and not open source; see [LICENSE](LICENSE). Third-party Go modules keep their own licences.
