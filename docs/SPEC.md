# antro: specification

Status: **draft for review** (rev 3: agent-first operation, autonomy rules with veto windows, §5.3; rev 2: §8.1 scheduling options). No app code is written until this spec is approved.
Date: 2026-12-04. Owner: Entropy. Time zone for everything the person sees: Asia/Taipei (UTC+8).

---

## 1. What antro is

antro is a program that runs on the person's Windows PC and acts as a command post for all of their social media accounts. It is one Go executable that serves:

- a **browser dashboard** at `http://127.0.0.1:7373`, laid out like YouTube Studio's channel management pages;
- a **local HTTP API** that does everything the dashboard does;
- an **MCP wrapper** (`antro mcp`) so AI agents can use that API as tools.

**antro is agent-first.** AI agents do the bulk of the work: they pick topics, write captions, attach finished media, schedule releases and watch performance. The person supervises: they set the rules for what agents may release on their own, approve or veto what the rules hold back, hand agents briefs, and can do anything by hand at any time. The dashboard is built around that: what agents are doing, what is waiting for the person, and what is about to go out.

It publishes automatically to **YouTube, Instagram and Facebook** through their free official APIs, and prepares posts for **X and TikTok**, which the person posts by hand and then logs. Running cost is $0.

### 1.1 Goals

1. One place to see every account: followers, recent posts, views, and what is scheduled.
2. One flow to publish a piece of content to many accounts, with per-platform captions and settings.
3. Scheduled releases, held by the platform wherever the platform supports it, so the PC can be off at release time.
4. AI agents are the main operators: they can research, draft, schedule and submit posts for release. **Autonomy rules** per brand and platform decide whether a submitted post waits for the person's approval or releases on its own after a **veto window** in which the person can stop it (§5.3).
5. The person can see every agent action, pause all agents with one switch, and take over any step by hand.
6. Adding an account is a sign-in. Adding a platform is one new module.

### 1.2 Non-goals (for v1)

- Video editing, captioning, thumbnails generation, or rendering. antro takes finished files.
- Replying to comments or DMs. (Comment counts are shown; moderation is out of scope.)
- Paid APIs. X and TikTok automation are deferred (see §17).
- Running in the cloud or on a phone. antro is local only; it is never exposed beyond `127.0.0.1`.
- Multiple human users. One person, one PC.

### 1.3 Brands and accounts

| Brand | Purpose | Accounts (target) | State today |
|---|---|---|---|
| A | Game dev progress and advertising | YouTube, Instagram, Facebook Page, X, TikTok | YouTube set up. Instagram and X exist, need setup. Facebook Page and TikTok to be created. |
| B | Interesting topics | YouTube, Instagram, Facebook Page, X, TikTok | Same as A. |

Brands are data, not code: the person can add brand C, or a second account on a platform, from Settings.

---

## 2. Glossary

| Term | Meaning |
|---|---|
| **Brand** | A group of accounts that share an identity (A, B, ...). |
| **Account** | One profile on one platform, e.g. "Brand A on YouTube". |
| **Content item** | One thing the person wants to release: a long video, a short, or a carousel, with its media files and base metadata. |
| **Post** | One content item going to one account. A content item sent to 5 accounts has 5 posts. |
| **Target** | The platform-specific settings of a post (caption, title, privacy, release time...). |
| **Auto platform** | Platform where antro uploads: YouTube, Instagram, Facebook. |
| **Manual platform** | Platform where the person posts by hand: X, TikTok. |
| **Platform-held schedule** | The platform stores the release time and releases on its own (PC can be off). |
| **App-held schedule** | antro stores the release time and publishes at that time (PC must be on). |
| **Confirm** | The person releasing their own draft (or an agent's) for upload/scheduling. Same effect as Approve. |
| **Agent** | An AI program using antro through MCP/API with its own named token (e.g. researcher, editor, publisher). |
| **Submit** | An agent asking for a draft to be released. The autonomy rule decides what happens next. |
| **Autonomy rule** | Per account (brand + platform): *Ask me*, *Auto unless I veto*, or *Agents off*. |
| **Veto window** | Under *Auto unless I veto*: the time before a submitted post auto-approves, during which the person can veto it. |
| **Approve / Veto** | Person actions on a submitted post. Veto sends it back to the agent with an optional note. |
| **Brief** | A request from the person to agents ("make a Short about X for brand B by Friday"). Agents claim and fulfil briefs. |
| **Activity** | The log of every action by agents, the person and the system. |

---

## 3. Architecture

```
 Browser (dashboard)           AI agent (Claude, etc.)
        │                              │ MCP over stdio
        │ HTTP + cookie                ▼
        │                       antro mcp  (thin wrapper)
        │                              │ HTTP + agent token
        ▼                              ▼
 ┌──────────────────── antro serve (one process) ────────────────────┐
 │  HTTP router: /ui (embedded static files)   /api/v1 (JSON)       │
 │  Services: content, posts, scheduler, stats sync, accounts/auth  │
 │  Platform modules: youtube | instagram | facebook | x | tiktok   │
 │  Store: SQLite (data/antro.db)   Media library (data/media/)     │
 │  Token vault: secrets encrypted with Windows DPAPI               │
 └──────────────────────────────────────────────────────────────────┘
        │ official APIs over HTTPS
        ▼
 YouTube Data API v3 · Instagram Graph API (Facebook Login) · Facebook Graph API
```

### 3.1 Technology choices

| Concern | Choice | Why |
|---|---|---|
| Language | Go (1.27, installed) | Single static binary, good HTTP and concurrency, matches BlondieBuilder. |
| Database | SQLite via `modernc.org/sqlite` (pure Go, no cgo) | Zero setup, one file, easy backup. WAL mode. |
| Migrations | Embedded numbered SQL files, applied at start | Simple and versioned. |
| UI | Server-rendered HTML templates + htmx + a small amount of vanilla JS, embedded with `embed.FS` | No Node build step; fast to iterate; ships in the binary. Charts with a small embedded chart library (uPlot). |
| Google API | `google.golang.org/api/youtube/v3`, `youtubeAnalytics/v2`, `golang.org/x/oauth2` | Official client, resumable upload built in. |
| Meta API | Hand-written client over `net/http` against Graph API (pinned version, config value, default v26.0) | Meta has no official Go SDK; the surface we need is small. |
| Secrets | Windows DPAPI (`CryptProtectData`, current-user scope) | Tokens are unreadable to other users and on other machines; no master password to remember. |
| MCP | Official Go MCP SDK (`github.com/modelcontextprotocol/go-sdk`), stdio transport | Standard way agents connect. |
| Media probe | `ffprobe` if found on PATH (optional) | Reads duration, resolution, codec for validation and thumbnails. Without it, antro only checks size and extension. |

### 3.2 Modularity and extension points

The person expects to change things after using it, so antro is built as a small core with replaceable parts. Every part below sits behind a Go interface, is chosen in one place (the composition root, `internal/app`), and can be added or swapped without touching the rest.

| Extension point | Interface (package) | Today | How to extend |
|---|---|---|---|
| Platforms | `platform.Platform` + `platform.Registry` (`internal/platform`) | youtube, instagram, facebook (auto); x, tiktok (manual) | Add a package under `internal/platform/<name>` that implements the interface and registers itself. Capabilities drive the UI and validation, so no UI code is needed. |
| Release policy | `policy.Policy` (`internal/policy`) | Rules per account: Ask me / Auto unless I veto / Agents off, plus guardrails | Policies are a chain: each guardrail (min window, daily cap, quiet hours, problems) is its own `policy.Rule`; add or remove rules in the chain. A completely different policy can replace the chain. |
| Agent roles | Data, not code (`agent` table + config) | researcher, editor, publisher | Roles are labels with a description and an optional permission profile; add one in the Agents page. Permissions are checked by capability (`draft`, `submit`, `withdraw`, `claim_brief`, ...), not by role name. |
| Storage | `store.Store` with per-entity repositories (`internal/store`) | SQLite (`internal/store/sqlite`) | Services depend only on the interfaces; another backend implements the same repositories. Schema changes are new numbered migration files. |
| Secrets | `vault.Vault` (`internal/vault`) | Windows DPAPI; AES-GCM key file on other OSes (dev and tests) | Implement `Seal`/`Open`. |
| Events | `events.Bus` (`internal/events`) | In-process pub/sub | Activity log, live dashboard (SSE), notifications and stats all subscribe to domain events (`post.submitted`, `post.approved`, ...) instead of calling each other. New features subscribe without changing the publishers. |
| Notifications | `notify.Notifier` | Windows toast, in-app bell | Add a notifier (email, Discord, phone push) and subscribe it to events. |
| Agent access | HTTP API is the single source of truth; MCP is a thin adapter | `antro mcp` | Another agent protocol is another thin adapter over the same API. |
| UI | Pages are server-rendered templates per feature folder (`internal/web`) | Home, Approvals, Content, ... | Add a page = add a template and a handler; navigation is a list. |

Rules that keep it modular:

- Domain packages (`content`, `posts`, `policy`, `scheduler`, ...) never import a platform package, the database driver or the HTTP layer. Platforms and storage plug in through interfaces.
- All time comes from a `clock.Clock` so scheduling and veto windows can be tested and simulated (the prototype's "skip time" becomes a test tool).
- Configuration has defaults in code, overrides in `config.toml`, and per-feature sections, so a new module adds its own section without touching others.
- Each milestone ships with unit tests for its interfaces, so swapping an implementation is checked by the same tests.

### 3.3 Processes and commands

| Command | What it does |
|---|---|
| `antro serve` | Runs the server, scheduler and stats sync. Default command. |
| `antro mcp` | Runs the MCP server on stdio; talks to a running `antro serve`. |
| `antro serve --background` | Same, with no console window; logs only to the log file. What sign-in and the desktop shortcut start. |
| `antro install` | Windows: adds a per-user Run key value (`HKCU\Software\Microsoft\Windows\CurrentVersion\Run`) so `serve --background` starts at sign-in, puts an `antro` shortcut (with the app icon) on the desktop, then starts antro and opens the dashboard. Same pattern as BlondieBuilder. |
| `antro uninstall` | Removes the Run key value and the desktop shortcut. Data is untouched. |
| `antro open` | What the desktop shortcut runs: starts antro in the background if it isn't answering, waits for it, then opens the dashboard. |
| `antro stop` | Asks the running antro to shut down gracefully (`POST /system/stop`) and waits until it has, up to 75 s. Uploads in progress save their place and resume on the next start. |
| `antro restart` | `stop`, then starts antro again in the background. Use it after replacing `antro.exe` with a new build. |
| `antro rollback` | Undoes the last self-update (§15.1): stops antro, puts `antro.old.exe` and the pre-update database back, starts it again. |
| `antro backup <path>` | Copies the database (online backup API) and config. Media is not copied. |
| `antro version` | Prints version. |

Only one copy runs per PC: `serve` first checks `/api/v1/health` on the port, and if antro already answers it opens the dashboard (unless `--background`) and exits. The tray icon is not in v1; `serve` opens the dashboard in the default browser on first start. The dashboard header has **Restart** and **Quit** buttons (each with a confirm dialog). Quit leaves a "antro has stopped" notice; Restart starts a fresh copy once the old one has let go of the port and database, then reloads the page when `/health` reports a new `instance` id. A new copy retries binding the port for 10 s, so a restart never races the old one.

### 3.4 Folders

```
D:\antro\                 the repo (source)
%APPDATA%\antro\
  config.toml             settings (no secrets)
  antro.db                SQLite database (tokens inside are DPAPI-encrypted)
  media\<item-id>\        copies of media files added to content items
  logs\antro-YYYY-MM-DD.log
```

Media is **copied** into the library when added, so moving or deleting the original file does not break a scheduled post. The library can be moved to another drive in Settings. Media for posts published more than N days ago (default 30) can be cleaned up from Settings → Storage; antro never deletes media on its own.

---

## 4. Data model

All times are stored in UTC (RFC 3339) and shown in the person's time zone (setting, default Asia/Taipei). IDs are ULIDs.

```
brand          id, name, color, sort_order, created_at
account        id, brand_id, platform, handle, display_name, avatar_url,
               platform_account_id, mode (auto|manual), status (connected|needs_reauth|not_connected|disabled),
               connected_at, last_sync_at
credential     account_id, kind (oauth_refresh|page_token|user_token), ciphertext (DPAPI),
               expires_at, scopes, updated_at
content_item   id, kind (long|short|carousel), title, description, tags[], brand_id (nullable),
               notes, created_by (person|agent:<name>), source_ref (e.g. studio:<project id>), created_at, updated_at
media          id, item_id, position, path, filename, bytes, sha256, mime,
               width, height, duration_ms, role (main|thumbnail|carousel_slide)
post           id, item_id, account_id, state (see §5), schedule_mode (now|platform|app|manual),
               release_at, caption, title, settings_json (platform-specific target fields),
               platform_post_id, permalink, remote_state, error, attempts, next_attempt_at (automatic retry),
               confirmed_at, confirmed_by (person|rule), published_at,
               created_by, created_at, updated_at,
               submitted_by, submitted_at, auto_approve_at (veto window end), approved_by (person|rule),
               veto_note, rationale (agent's reason for the post, shown to the person)
agent          id, name, role, token_id, status (idle|working|paused), current_task, last_seen_at
autonomy_rule  account_id, mode (ask|auto|off), veto_hours, daily_cap, updated_at
guardrail      key, value   (all_agents_paused, min_veto_hours, quiet_hours, ...)
brief          id, brand_id, kind, title, notes, due_at, state (open|claimed|drafted|done|dropped),
               claimed_by, item_id, created_at
activity       id, at, actor (person|agent:<name>|system|rule), verb, object_type, object_id, message
post_event     id, post_id, at, from_state, to_state, actor (person|agent:<name>|system), message
upload_session key (post id), platform, state (platform JSON: session URL, file size/mtime), updated_at   (for resuming uploads)
stat_snapshot  id, account_id, remote_id ('' = account-level), at, metric, value     (followers, views, likes, comments, posts, ...)
api_usage      platform, bucket, day (in the bucket's reset time zone), units_used
app_secret     name, ciphertext (vault-sealed), updated_at   (platform app credentials, e.g. the Google OAuth client)
agent_token    id, name, token_hash, created_at, last_used_at, revoked_at
setting        key, value
```

`settings_json` holds the target fields from §7 for that platform, validated by the platform module.

---

## 5. Post lifecycle

### 5.1 States

```
                 person edits / agent edits
                        ┌────┐
                        ▼    │
   (created) ──────► DRAFT ──┘
                        │ person presses Confirm (only a person)
                        ▼
                   CONFIRMED ──────────────────────────────────┐
          auto platform │                         manual platform│
                        ▼                                         ▼
                   UPLOADING ──fail──► FAILED ◄──┐          AWAITING_MANUAL
                        │                 │ retry│               │ person marks "Posted" (+ optional link)
        ┌───────────────┼──────────────┐  └──────┘               ▼
        ▼               ▼              ▼                       LOGGED
 SCHEDULED_PLATFORM  QUEUED_APP     PUBLISHED
 (platform releases) (antro waits)     ▲
        │               │ at release   │
        └──► PUBLISHED  └──► PUBLISHING ┘
```

Agent submissions add three states before CONFIRMED: DRAFT → (agent submits) → AWAITING_APPROVAL or VETO_WINDOW → (person approves, or the window ends) → CONFIRMED; a veto sends it to VETOED, which the agent edits back into DRAFT. See §5.3.

| State | Meaning |
|---|---|
| DRAFT | Editable by person or agent. Nothing has touched a platform. |
| AWAITING_APPROVAL | An agent submitted it and the rule is *Ask me* (or the post can't auto-approve, see §5.3). Waits for the person. |
| VETO_WINDOW | An agent submitted it under *Auto unless I veto*. Auto-approves at `auto_approve_at` unless the person vetoes. |
| VETOED | The person vetoed it. Back with the agent as a draft, with the person's note. |
| CONFIRMED | Person confirmed; waiting for an upload slot. |
| UPLOADING | Media is being sent. Progress (bytes) is shown. Resumable on restart. |
| SCHEDULED_PLATFORM | Uploaded; the platform holds the release time. PC may be off. |
| QUEUED_APP | Media validated and waiting for antro to publish at `release_at`. For Instagram, the container is created close to release time (containers expire after 24 h). |
| PUBLISHING | Release time reached; antro is publishing. |
| PUBLISHED | Live. `permalink` set. |
| AWAITING_MANUAL | Manual platform: a prepared post is waiting for the person. |
| LOGGED | Person posted it by hand and logged it. |
| FAILED | Error shown with the platform's message and a Retry button. |
| CANCELLED | Person cancelled. For SCHEDULED_PLATFORM, cancel also deletes the scheduled item on the platform (asks first). |

Every transition writes a `post_event` row, shown as a timeline on the post page.

### 5.2 Rules

- **Agents can submit; only the person or an autonomy rule can approve.** An agent can never approve, veto, or change rules. The API enforces this by token type (§11.2), not just by the UI.
- Editing a post after Confirm is allowed while the platform allows it (e.g. YouTube title/description/publishAt can be changed while private-scheduled). The change is applied with the same Confirm step.
- A content item's posts are independent: one failing does not block the others.
- **Missed releases.** If antro was off when a QUEUED_APP post's time passed, on start it does **not** publish late on its own. It marks the post "Missed", shows a banner, and the person chooses Publish now / Reschedule / Cancel. (Open question Q3.)
- Retries: network errors and 5xx retry automatically 3 times with backoff (1 min, 5 min, 15 min). Auth errors mark the account `needs_reauth` and fail the post with a "Reconnect" button. Validation and policy errors never auto-retry.

---

### 5.3 Autonomy rules and veto windows

Each account has one rule, set in **Agents → Rules** (a brand × platform grid; a brand-level shortcut sets all its accounts):

| Rule | When an agent submits a post |
|---|---|
| **Ask me** | Post goes to AWAITING_APPROVAL. Nothing happens until the person approves. |
| **Auto unless I veto** | Post goes to VETO_WINDOW with `auto_approve_at = release_at − veto_hours` (or `now + veto_hours` for "release when approved"). At that time antro approves it on the person's behalf (`approved_by = rule`) and it continues as if confirmed. |
| **Agents off** | Submission is refused (`403 agents_off`). Agents can still draft for it; the person releases by hand. |

Starting defaults (Q9): brand A *Ask me* on every account; brand B *Auto unless I veto* with a 12-hour window.

Guardrails that apply on top of the rules:

- **Too close to release:** if `auto_approve_at` would be less than `min_veto_hours` (default 1 h) from now, the post goes to AWAITING_APPROVAL instead. A veto window is never shorter than this.
- **Problems block auto-approval:** any validation problem (caption too long, account needs reconnect, ...) sends the post to AWAITING_APPROVAL with the problems listed.
- **Daily cap:** at most `daily_cap` agent posts per account per day (default 3) can auto-approve; the rest wait for approval.
- **Pause all agents:** one switch in the top bar. While paused, agent tokens are read-only, nothing auto-approves, and VETO_WINDOW timers stop (they resume with the remaining time).
- **Quiet hours** (optional): no auto-approval between set hours; posts due then wait for approval.
- Changing a rule never touches posts already submitted; it applies to the next submission.

What the person sees and can do:

- Every VETO_WINDOW post shows a countdown ("auto-approves in 5 h 12 min") with **Approve now**, **Edit** and **Veto**.
- **Veto** asks for an optional note ("too clickbaity", "wrong thumbnail"). The post becomes VETOED and the note is returned to the agent through `get_feedback`.
- Editing a submitted post by hand is allowed; it keeps its state and timer.
- Agents can **withdraw** or edit their own submissions while they are DRAFT, AWAITING_APPROVAL, VETO_WINDOW or VETOED. Once approved, only the person can change or cancel them.
- Windows notifications: new post awaiting approval; post auto-approving within 1 hour (optional); daily 9:00 digest of what agents will release today.

## 6. Platform module interface

Each platform is a Go package under `internal/platform/<name>`. The required interface is small, and what a platform can do beyond it is a set of **optional interfaces** that callers discover with a type assertion (`internal/platform/contracts.go`). A manual platform (X, TikTok) implements only the core; a platform that signs in some other way adds its own connector interface without touching the others.

```go
type Platform interface {                // required
    ID() string                          // "youtube", "instagram", ...
    Mode() Mode                          // Auto or Manual
    Capabilities() Capabilities          // formats, hold (platform/app/manual), limits, target FieldSpecs
}

type OAuthConnector interface {          // accounts connect through a browser sign-in
    Provider() string                    // OAuth app name: "google", "meta" (shared by IG + FB)
    OAuthConfig(ctx) (*oauth2.Config, error)   // ErrNotConfigured until the platform app is set up
    AuthOptions() []oauth2.AuthCodeOption
    Discover(ctx, *http.Client) ([]AccountInfo, error)  // accounts the sign-in grants
}

type Publisher interface {               // antro publishes itself
    Validate(ctx, Post) []Problem
    Upload(ctx, Session, Post, Progress) (Result, error)
    UpdateScheduled(ctx, Session, Post) error
    CancelScheduled(ctx, Session, Post) error
}

type StatsSource interface {
    AccountStats(ctx, Session) (AccountInfo, Snapshot, error)
    PostStats(ctx, Session, remoteIDs []string) ([]Snapshot, error)
}
// Later: AppPublisher (Publish at release time, M3), ManualHelper (PrepareManual, M4), Importer (ListRecentPosts, M5).
```

The accounts service runs the OAuth flow for every `OAuthConnector` (state, PKCE, loopback redirect, sealed token storage, refresh, "needs reconnect" on a revoked sign-in) and hands platforms an authorised `Session` (an `*http.Client` that adds and refreshes the account's token). Platform modules never see the database, the vault or the HTTP server; they get a quota `Spender` and a `ResumeStore` injected.

`Capabilities` drives the UI: which formats an account can receive, which schedule modes it offers, caption length, and the per-post target fields (`FieldSpec`). The publish form is generated from it, so a new platform needs no UI code beyond an optional icon.

---

## 7. Platforms

Values marked **(verify)** come from current docs but must be checked against the live API in milestone M1, because sources disagree.

### 7.1 YouTube (auto)

- **API:** YouTube Data API v3 (`videos.insert` resumable upload, `videos.update`, `thumbnails.set`, `playlistItems.insert`, `channels.list`), YouTube Analytics API v2 for views and watch time.
- **Setup once:** a Google Cloud project with a **Desktop app** OAuth client, plus YouTube Data API v3 and YouTube Analytics API enabled. Two kinds of project ([Google](https://support.google.com/cloud/answer/15549945)):
  - **Personal mode**: no verification, no 7-day expiry, but only the creating Google account can sign in. That excludes **Brand Account** channels, which Google treats as separate accounts (found 2026-12-04: the person's channels are Brand Accounts; picking the personal account gives "no channel", picking the channel gives an access request).
  - **External** (used): the person is a test user; a Brand Account may sign in when a test user manages it. In **Testing**, authorizations and refresh tokens expire 7 days after consent, so antro marks the account "Needs reconnect"; **Publish app** (In production) removes the expiry. Unverified, it shows a warning screen and has a lifetime cap of 100 users, which is fine for one person. Publishing may need a homepage, privacy policy and authorized domain on the Branding page (autumn 2026 reports). The client JSON is pasted on the Accounts page or saved as `%APPDATA%\antro\google-client.json` (imported on start) and stored vault-sealed. Scopes: `youtube.upload`, `youtube.readonly`, `yt-analytics.readonly`, plus `youtube.force-ssl` for editing scheduled videos.
- **Sign-in:** OAuth loopback redirect to `http://127.0.0.1:7373/oauth/google/callback`. One sign-in per channel; if a Google account owns several channels (brand accounts), the person picks the channel in Google's chooser, which shows a Brand Account channel under the Brand Account's name (it can differ from the channel's); if the channel already belongs to another brand, antro refreshes its sign-in there and shows a warning.
- **Formats:** long video and Short. A Short is a vertical (9:16) or square video up to 3 minutes; YouTube decides "Short" from the file, antro adds `#Shorts` to the description only if the person enables it. Carousels: not supported (YouTube community posts have no API).
- **Target fields:** title (≤100 chars), description (≤5000), tags, category, privacy (public/unlisted/private), release time, made for kids (required yes/no), contains synthetic/altered content (yes/no), playlist(s), custom thumbnail (long videos), notify subscribers, license, default language.
- **Scheduling:** platform-held. Upload as `private` with `status.publishAt`; YouTube makes it public at that time.
- **Quota (verified 2026-12-04, [Google's table](https://developers.google.com/youtube/v3/determine_quota_cost), updated 2026-12-03):** `videos.insert` and `search.list` each have their own bucket of **100 calls a day**; everything else shares **10,000 units a day** (`videos.update` 50, `thumbnails.set` 50, `videos.list`/`channels.list` 1). All reset at midnight Pacific. So both channels together can upload up to 100 videos a day. antro tracks every bucket in `api_usage` before calling, shows them on the Accounts page, and refuses a call that would go over with a clear "quota used up until …" message.
- **Release and cancel:** a scheduled video can only be scheduled to go **public** (YouTube's `publishAt` rule); antro blocks other combinations at validation. Cancelling a scheduled release sets the video to private with no release time; antro never deletes a video.
- **Stats:** subscribers, total views, video count (`channels.list`, every 6 hours since M1; YouTube updates the channel's video and view totals late, so the public uploads are counted too, up to 200, via `playlistItems.list` and `videos.list`, and the larger number is kept); per-video views, likes, comments (`videos.list`, 50 per call); watch time and views over time (Analytics API, M5).

### 7.2 Instagram (auto)

- **API:** Instagram Graph API **with Facebook Login** (not "Instagram Login"), because only this route offers resumable upload from the PC (no public video hosting needed).
- **Setup once:** each Instagram account is a professional account (Creator or Business) linked to its brand's Facebook Page. One Meta developer app (Business type) owned by the person, in Development mode, with the person as admin. No App Review is needed while the app only serves accounts the person administers. (verify that Development mode allows publishing for app roles; this is the current documented behaviour.)
- **Permissions:** `instagram_basic`, `instagram_content_publish`, `instagram_manage_insights`, `pages_show_list`, `pages_read_engagement`, `business_management`.
- **Formats:** Reel (video), single image or video post, carousel of 2 to 10 images and/or videos (Reels cannot be carousel items). Stories: out of scope for v1.
- **Upload flow:** create container (`media_type=REELS` or `VIDEO` for carousel items, `upload_type=resumable`) → send bytes to `rupload.facebook.com` → poll container `status_code` until `FINISHED` → `media_publish`. Images: Meta requires an `image_url`; antro serves images to Meta through a **temporary public URL** only if one is available, otherwise images go through the Facebook Page photo upload route. **This is a known gap; see open question Q4.**
- **Target fields:** caption (≤2200 chars, ≤30 hashtags, ≤20 @mentions), cover image or cover frame offset (Reels), share Reel to feed (yes/no), location (optional, by Page ID), collaborators (optional), AI-generated label (`is_ai_generated`).
- **Scheduling:** app-held (no native scheduling in the API). Container is created and uploaded ~30 minutes before release (containers expire after 24 h), then published at release. PC must be on.
- **Limits:** 100 API-published posts per rolling 24 h per account **(verify; older docs say 50)**. antro reads `content_publishing_limit` before publishing.
- **Stats:** followers, media count; per-post reach, likes, comments, saves, shares, plays.

**As built in M3 (2026-12-05):** package `internal/platform/instagram`, sharing the sign-in in `internal/platform/meta`. Every standalone video is a Reel (`media_type=REELS`; a 16:9 "long" video is published as a Reel with a warning); carousel children may be images or videos; one slide posts as a single image or Reel. Images are JPEG only (blocking problem otherwise). Images go through the Page photo route (Q4 option a): unpublished photo on the linked Page, its `images[0].source` as `image_url`, deleted after the container finishes. A post with a release time is *prepared* 30 minutes ahead (`AppPublisher.PrepareLead`) and moves to QUEUED_APP; at release antro calls `media_publish`. A release more than 15 minutes overdue becomes MISSED (Q3: wait for the person; "Publish now" clears the time). An interrupted PUBLISHING post goes to FAILED, never retried by itself, so it can't post twice. Editing a prepared post is not possible (cancel and recreate). Collaborators, location, cover offset and the AI label are optional fields. Stats: followers and media count, per-post likes, comments, views.

### 7.3 Facebook Page (auto)

- **API:** Graph API, Page access token derived from the same Meta app and sign-in as Instagram.
- **Permissions (in addition):** `pages_manage_posts`, `pages_read_user_content`, `read_insights`.
- **Formats:** Page video (long), Page Reel (vertical, 3 to 90 seconds **(verify)**), photo post and multi-photo post (used for "carousel" content items).
- **Target fields:** description, title (videos), privacy is always public for Pages, thumbnail (videos), AI label where offered.
- **Scheduling:**
  - Page videos and photo posts: platform-held with `scheduled_publish_time` (10 minutes to 6 months ahead).
  - Reels: the `video_reels` endpoint documents `scheduled_publish_time` with `video_state=SCHEDULED` **(verify)**. If it works in M1, Reels are platform-held; otherwise app-held.
- **Limits:** Reels: 30 API-published per rolling 24 h per Page.
- **Stats:** Page followers, per-post views, reactions, comments, shares.
- **Tokens:** a long-lived user token is exchanged for Page tokens, which do not expire while the person stays admin and doesn't change password. antro checks token health daily (`debug_token`) and flags `needs_reauth` early.

### 7.4 X (manual)

- antro prepares an **X kit**: post text (≤280 chars counted the way X counts, URLs as 23), the media file(s) to attach (≤4 images or 1 video), and an "Open X" button (`https://x.com/compose/post`, opened in the person's browser).
- The kit page has: Copy text, Open the media folder in Explorer (file selected), checklist, and **Mark as posted** with an optional link to the live post.
- Reminder at release time (§10).
- Stats: entered by hand if the person wants (optional fields on the logged post), otherwise none.

### 7.5 TikTok (manual)

- Same kit pattern: caption (≤2200), hashtags, the video file, "Open TikTok upload" (`https://www.tiktok.com/upload`), and a checklist covering settings TikTok asks for (who can view, comments, duet/stitch, AI-generated content label, disclose branded content).
- Mark as posted with optional link. Stats manual or none.

**As built in M4 (2026-12-05):** packages `internal/platform/x` and `internal/platform/tiktok`, each a core `Platform` (Mode Manual, Hold manual) plus the optional `platform.ManualHelper` (`ValidateManual`, `PrepareManual` returning a `Kit`). Flow: Confirm → CONFIRMED → the worker moves it to AWAITING_MANUAL at once (nothing is uploaded; the release time only schedules the reminder) → at the release time (or immediately if none) antro raises one reminder (post event, Windows toast, Manual queue badge; `post.reminded_at` makes it once even across restarts) → the person presses **Mark as posted** (optional link and optional views/likes/comments) → LOGGED. **Undo** moves a logged post back to the queue; **Skip** cancels it. A reminder can only fire while antro runs; a kit that is overdue stays in the queue marked "Due since" (no Missed state for manual posts).
- Accounts are added by typing the handle or pasting the profile address (Accounts page → "Add X"; `POST /api/v1/accounts/manual`, person only). No sign-in, nothing stored in the vault.
- Text: caption plus the item's tags as hashtags not already in the caption. X counts like X (links 23, CJK and emoji 2, limit 280, blocking); TikTok limit 2200 characters.
- X: up to 4 images or one video, never mixed (blocking); video over 2 min 20 s warns (standard accounts can't post it). Fields: who can reply, image alt text.
- TikTok: video up to 60 min, photo mode up to 35 images. The **AI-generated content** question is required (blocking until answered), like YouTube's "made for kids". Fields shown in the checklist: who can view, comments, Duet, Stitch, AI label, branded content.
- "Show in folder" asks the server to open Explorer with the file selected (`POST /posts/{id}/reveal`, person only, only files that belong to the post). The page is `/manual`; agents can read it (`GET /api/v1/manual`, MCP `manual_queue`) but only the person marks a post as posted.
- Not built: stats import for manual posts (the numbers the person types are stored in the post's settings under `manual_stats` for M5 to read), a toast click that opens the exact kit (it opens the Manual queue).

**As built in M3:** package `internal/platform/facebook`. Page videos use the chunked start/transfer/finish upload on `graph-video.facebook.com` (resumable by saved offset); Reels use `video_reels` start, bytes to the returned upload URL, finish with `video_state=PUBLISHED` or `SCHEDULED` **(verify live)**; photo posts use `published=false` photos plus `attached_media` on `/feed`. Scheduling is platform-held with a 10 minute to 180 day window checked in validation. Cancelling a scheduled post **deletes** it from the Page (`Capabilities.CancelDeletes`), and the cancel dialog says so. Reels count against a 30 per UTC day bucket (approximation of Meta's rolling 24 h). Token health: a Graph error 190 marks the account "Needs reconnect" through the normal 6-hourly stats sync; the daily `debug_token` check is not built yet.

**Sign-in as built:** `meta.Core` implements `platform.GrantConnector`: the browser sign-in returns a short-lived user token, antro exchanges it for a long-lived one, lists `me/accounts` with each Page's token and linked Instagram account, and stores one non-refreshing token per account (`TokenType` "OAuth", accepted by Graph and rupload). One sign-in therefore creates the Facebook Page and Instagram accounts together, in the brand the person pressed Connect on; the person picks only that brand's Page in Meta's dialog. The setup guide is `docs/meta-setup.md`.

### 7.6 Format matrix

| Format | YouTube | Instagram | Facebook | X (manual) | TikTok (manual) |
|---|---|---|---|---|---|
| Long (16:9) | Video | Video post (feed) | Page video | Video | Video (if ≤ 60 min) |
| Short (9:16) | Short | Reel | Reel | Video | Video |
| Carousel | — | Carousel | Multi-photo post | Up to 4 images | Photo mode |

When the person selects accounts that can't take the format, they are shown greyed out with the reason.

---

## 8. Scheduling engine

- A single scheduler goroutine wakes every 30 seconds and on any change. It processes, in order: posts due to start an upload (CONFIRMED), app-held posts due for pre-upload (QUEUED_APP within 30 min of release), app-held posts due to publish, manual reminders due, stat syncs due.
- Upload concurrency: 1 upload per platform at a time, 2 in total (setting), so the person's network stays usable.
- Uploads resume from `upload_session` after a restart or a network drop.
- The scheduler never publishes anything that lacks `confirmed_at` set by a person.
- The scheduler holds a Windows "keep awake" request (`SetThreadExecutionState`) only while an upload or app-held publish is in progress or due within 10 minutes, so the PC does not sleep mid-upload. It does not wake a sleeping PC.
- The Dashboard and Calendar mark every app-held post with "PC must be on" so the person knows which releases depend on the PC.

### 8.1 Schedule any time, release on time

The person can schedule a post whenever they like, days or weeks ahead. What happens at release time depends on the platform:

| Platform | Who releases | PC needed at release? |
|---|---|---|
| YouTube (long and Shorts) | YouTube (`publishAt`) | No. Upload happens right after Confirm. |
| Facebook Page video and photo posts | Facebook (`scheduled_publish_time`, 10 min to 6 months ahead) | No. |
| Facebook Reels | Facebook if `video_state=SCHEDULED` works in M1 **(verify)**, otherwise antro | No if verified. |
| Instagram (Reels, posts, carousels) | antro. The Instagram API has no scheduled publish time; schedulers like Buffer and Later hold the post on their own servers and publish it at release. | **Yes**, unless option C below is used. |
| X, TikTok (manual) | The person, after a reminder | Reminder needs antro running. |

So the only real gap is Instagram. The Instagram publish has two halves: the upload (create a container and send the bytes, which needs the file and so needs the PC), and the publish (one small `media_publish` call with the container ID). A container stays valid for 24 hours. Options:

| Option | How it works | Cost | PC at release | Trade-offs |
|---|---|---|---|---|
| **A. PC on** (v1 default) | antro uploads ~30 min before release and publishes on time. | $0 | Must be on and awake | Simplest. If the PC is off, the release is missed (see §5.2 Missed releases). |
| **B. Always-on mini host** | Run antro itself on a small always-on machine (Raspberry Pi, old laptop, mini PC) instead of the main PC. | Hardware you may already own | Main PC can be off | Media must be copied to that machine; still fully local; more setup. |
| **C. Release relay** (recommended add-on) | antro uploads the container as early as allowed (up to 24 h before release) and hands the container ID, release time and a publish-only token to a tiny scheduled cloud function (for example a free Cloudflare Worker with a 1-minute cron). The relay makes the single `media_publish` call on time and reports back when antro next runs. | $0 (free tier) | Off at release; PC must be on at some point in the 24 h before | A Meta token lives in the cloud (stored as an encrypted secret, publish scope only). One more thing to set up. |
| D. Paid scheduler | Hand Instagram to Buffer/Later/Upload-Post. | Monthly fee | Off | Against the $0 goal; dropped earlier. |

**Recommendation:** ship **A** in v1, with every Instagram release marked "PC must be on" and the missed-release prompt. Add **C** as milestone M8, behind a setting ("Release relay: off / on"), once the Meta module is proven in M3. With C on, the calendar mark changes from "PC must be on at 20:00" to "PC must be on once between 20:00 yesterday and 19:30 today", and antro shows a warning on the dashboard if a relay-held post's upload window opens while it is not running.

---

## 9. Accounts and authentication

- **Settings → Accounts** lists brands and their accounts. "Connect" opens the platform's own login page in the person's default browser. After consent the platform redirects to `http://127.0.0.1:7373/oauth/<provider>/callback`; antro exchanges the code and stores the credentials encrypted.
- Meta sign-in connects Instagram and Facebook together: after login, antro lists the Pages and linked Instagram accounts the person administers and lets them assign each one to a brand.
- App credentials (Google client ID/secret, Meta app ID/secret) are entered once in **Settings → Platform apps** and stored in the vault. A setup guide page (§16) walks through creating them.
- **Account health**: connected / needs reconnect / not connected / disabled, shown everywhere the account appears. A daily check refreshes tokens and warns 7 days before a known expiry.
- Disconnect removes stored credentials and (optionally) revokes them on the platform.

---

## 10. Notifications

- Windows toast notifications (via the WinRT toast API, no extra app) for: manual post due ("Time to post on TikTok — Brand A"), upload failed, account needs reconnect, missed release. Clicking opens the relevant dashboard page.
- An in-app bell with the same list, kept until dismissed.
- Optional (setting, off by default): daily summary at 9:00 of what releases today.

---

## 11. HTTP API

Base: `http://127.0.0.1:7373/api/v1`. JSON in and out. Listens on loopback only; requests with a non-loopback `Host` or `Origin` header are refused (protects against DNS rebinding and other websites).

### 11.1 Endpoints

| Method & path | Purpose | Agent token? |
|---|---|---|
| `GET /brands`, `POST /brands`, `PATCH /brands/{id}` | Brands | read only |
| `GET /accounts` | Accounts with status and headline stats | yes |
| `GET /accounts/{id}` | One account, profile, capabilities | yes |
| `GET /accounts/{id}/stats?from&to&metric` | Time series | yes |
| `GET /overview?from&to` | All-accounts summary (followers, views, top posts, upcoming) | yes |
| `GET /content?kind&brand&state&q&page` | Content items list | yes |
| `POST /content` | Create a content item in one call: `{kind, title, description, tags, brand_id, source_ref, media:[{path, role}], posts:[{account_id, title?, caption?, settings, release_at}]}`. Nothing is kept if any part fails. | yes |
| `GET /content/{id}` | Item with media and posts | yes |
| `PATCH /content/{id}` | Edit item (only while all its posts are DRAFT, for agents) | yes (drafts only) |
| `POST /content/{id}/media` | Add media by local file path or multipart upload | yes |
| `DELETE /content/{id}` | Delete item and its draft posts | person only |
| `POST /content/{id}/posts` | Add targets (accounts) as draft posts | yes |
| `PATCH /posts/{id}` | Edit a post's target fields | yes (DRAFT only) |
| `POST /posts/{id}/validate` | Run platform validation, returns problems | yes |
| `POST /content/{id}/confirm` | Confirm selected draft posts | **person only** |
| `POST /posts/{id}/submit` | Submit a draft for release; the autonomy rule decides the next state | yes |
| `POST /posts/{id}/withdraw` | Take back an agent's own submission | yes (own, before approval) |
| `POST /posts/{id}/approve`, `/veto` | Approve, or veto with a note | **person only** |
| `GET /feedback?agent` | Vetoes and notes addressed to an agent | yes |
| `GET /briefs`, `POST /briefs/{id}/claim`, `PATCH /briefs/{id}` | Briefs for agents | yes (claim, update own) |
| `POST /briefs` | Create a brief | person only |
| `GET /activity?actor&from` | Activity log | yes |
| `POST /activity` | Agent logs what it is doing ("cutting video for brief X") | yes |
| `GET/PUT /rules`, `PUT /guardrails` | Autonomy rules and guardrails | read only for agents |
| `POST /posts/{id}/cancel`, `/retry`, `/mark-posted` | Lifecycle actions | **person only** |
| `GET /posts?state&account&from&to` | Posts list (calendar, queue) | yes |
| `GET /posts/{id}/events` | Timeline | yes |
| `GET /usage` | API quota usage per platform bucket | yes |
| `GET /platforms` | Registered platforms with capabilities and target fields | yes |
| `GET /platform-apps`, `PUT /platform-apps/{name}` | Platform app setup status; save an app's client JSON (sealed) | read only |
| `POST /accounts/connect` | Start a sign-in `{platform, brand_id}` → `{auth_url}`; the browser returns to `/oauth/{provider}/callback` | person only |
| `POST /accounts/{id}/sync`, `DELETE /accounts/{id}` | Refresh profile and stats; disconnect | sync: yes; delete: person only |
| `GET /posts/{id}`, `POST /posts/{id}/unconfirm`, `POST /posts/{id}/push` | One post with its problems and plan; take a confirmed or failed post back to draft; apply saved changes to a post the platform already holds (title, description, release time, settings) | get: yes; others person only |
| `GET /media/{id}/file` | A media file from the library (dashboard preview) | yes |
| `GET /events/stream` | Server-sent events for live progress | dashboard only |
| `GET /health` | Liveness, version, and an `instance` id that changes on every start | yes |
| `GET /update`, `PUT /update/settings`, `PUT`/`DELETE /update/token`, `POST /update/check`, `POST /update/install`, `POST /update/rollback` | Self-update status and controls (§15.1); install and rollback answer 202 then restart | status: yes; the rest person only |
| `POST /media?name=` | Raw file body from a drag and drop; stored as `media/incoming/<time>-<name>`, answers `{path}` (browsers never reveal a dropped file's path) | person only (dashboard) |
| `POST /system/stop`, `POST /system/restart` | Graceful stop, or stop and start again; answers 202 then shuts down | person only (dashboard and CLI) |

Errors: `{ "error": { "code": "quota_exceeded", "message": "...", "details": {...} } }` with an HTTP status that matches.

### 11.2 Who can do what

- **Dashboard (person):** session cookie, set when the dashboard is opened from the PC (same-origin, `SameSite=Strict`, CSRF token on writes). Full rights.
- **Agent tokens:** created in Agents, named per agent, shown once, stored hashed. Sent as `Authorization: Bearer`. An agent token can read everything, create and edit drafts, attach media, submit and withdraw its own posts, claim briefs and log activity. It **can never** confirm, approve, veto, cancel an approved post, retry, mark posted, delete, connect accounts, or change rules, guardrails or settings. These endpoints return `403 person_required` for agent tokens regardless of request content. Releases happen only through the person or an autonomy rule the person set.
- Every write records the actor (`person` or `agent:<name>`), and agent-created drafts carry a badge in the UI.

---

## 12. MCP wrapper

`antro mcp` is a stdio MCP server. It reads the agent token from `ANTRO_TOKEN` and the server address from `ANTRO_URL` (default `http://127.0.0.1:7373`). It is a thin translation layer: each tool is one or two API calls, so the API stays the single source of truth.

| Tool | Does |
|---|---|
| `list_accounts` | Accounts by brand, status, capabilities |
| `get_overview` | Cross-account summary for a period |
| `get_account_stats` | One account's followers, views, likes, comments, daily series and post numbers over a period |
| `get_analytics` | Same for everything, a brand or an account, plus platform breakdown and top posts |
| `list_content` / `get_content` | Browse items and their posts |
| `list_posts` | Upcoming, published, failed, by account or date |
| `create_draft` | Content item + media path(s) + target accounts + per-platform fields + rationale, in one call |
| `update_draft` | Edit a draft item or draft post |
| `validate_draft` | Platform checks; returns problems to fix |
| `submit_for_release` | Submit draft posts; returns per post what the rule did (awaiting approval / veto window ends at T / refused) |
| `withdraw` | Take back an own submission before approval |
| `get_rules` | The autonomy rule and guardrails for each account, so the agent can plan |
| `get_feedback` | Vetoes and notes from the person |
| `list_briefs` / `claim_brief` / `update_brief` | Work requested by the person |
| `log_activity` | Report what the agent is doing, shown live on the dashboard |
| `get_usage` | Quota left today |

There is deliberately **no** approve/publish tool. The only paths to release are the person or an autonomy rule the person set.

Media paths given by agents must be inside allowed folders (setting; default: the person's Videos folder and `D:\`), to stop an agent from attaching arbitrary files.

### 12.1 As built in M6

- **Who is calling.** A request with `Authorization: Bearer antro_...` is that agent. Since M7 a request without a token is the person only if it carries the session secret (below); otherwise it is refused with `401 session_required`. The API still enforces everything below for token holders.
- **Agent writes are an allowlist** (`internal/httpapi/auth.go`): create/edit drafts, attach media, add targets, validate, submit, withdraw, claim and update briefs, log activity, sync an account. Any other non-read request with a token is `403 person_required`, so a new endpoint is person-only until added on purpose. While agents are paused, writes are `403 agents_paused`.
- **Agents never touch the person's work.** An agent can't edit an item or post the person made, nor an item whose posts are submitted or released (withdraw first).
- **Media folders.** Agents may attach files only from `agents.media_roots` in config.toml (default: the Videos folder and `D:\`) and the drag-and-drop folder; links are resolved before the check.
- **Added endpoints:** `GET /approvals`, `GET/PUT /rules`, `GET/PUT /guardrails`, `GET/POST /agents`, `POST /agents/{id}/token|revoke`, `DELETE /agents/{id}`, `GET /overview`, `GET /feedback`, `GET/POST /activity`, briefs as in §11.1. `GET /posts?state=` takes several states, comma separated. `create_draft`'s `rationale` is saved as the item's notes; `submit_for_release` takes its own rationale.
- **Agent set-up.** Agents page, or `antro agent add <name>`, prints the token once and an `.mcp.json` snippet running `antro mcp` with `ANTRO_TOKEN` and `ANTRO_URL`.

### 12.2 As built in M7

- **Session secret** (`internal/session`). A random secret lives in `%APPDATA%\antro\session.key` (kept across restarts). The browser gets it as an HttpOnly, SameSite=Lax cookie through a one-time sign-in link (`/session/enter?code=...`, valid 60 s, single use) that antro itself opens: the shortcut, `antro open`, first start. The `antro` command reads the file and sends `X-Antro-Session`; with `ANTRO_TOKEN` set it acts as that agent instead. Cookie writes marked cross-site by the browser are refused. `/api/v1/health` and `/static/` stay open (the launcher checks health). A browser with no cookie sees a page saying to open antro from its shortcut. Set `server.trust_local_programs = true` in config.toml to go back to trusting any local program. **Limit:** a program running as the same Windows user can read the file, so this keeps out browsers, other users and programs that only know the address, not an agent that goes looking for the file.
- **Notifications** (`internal/notify`, migration 0006). Every notice goes in the bell (`GET /notices`, `POST /notices/read|dismiss`; kept until dismissed, pruned after 3 months). Kinds: manual post due, release failed, account needs reconnect, release missed, backup failed, daily summary. Each kind's Windows toast is a setting (default on); the 9:00 summary (person's time zone, once a day, off by default) is a setting too. `GET/PUT /notifications/settings`, `POST /notifications/test`. Agents can read notices but not change them or the settings.
- **Backups** (`internal/backup`). A copy of the database each day (checked hourly, first one at start) into `%APPDATA%\antro\backups\daily-<UTC time>.db`, newest 7 kept; "Back up now" makes `manual-*.db`; the updater's `pre-<version>.db` are never deleted. `antro restore [file name]` (antro stopped) puts one back and keeps the replaced database as `before-restore.db`. Media files are not in the copy. `GET /backups`, `POST /backups`.
- **Setup guide** page: ten steps whose done/not done is computed from antro's own state (start at sign-in, Google app, YouTube channel, Meta app, Instagram/Facebook, X/TikTok accounts, first agent, notifications check, updates, backups). Optional steps do not count against "done".
- **Settings** also shows time zone, data and media folders and who may use antro. The time zone is still changed in config.toml.
- **Not built:** Calendar and outside-post import (still M5 gaps), toast click opening the exact item, restoring from the dashboard, a dashboard time-zone picker.

---

## 13. Dashboard UI

Modelled on YouTube Studio's channel pages, then adapted for many accounts. Light and dark theme follow the OS.

### 13.1 Layout

- **Top bar:** antro logo, search (content titles, captions), notifications bell, **Create** button (Upload video / Create Short / Create carousel).
- **Left sidebar:**
  - **Account switcher** at the top, like Studio's channel avatar: "All accounts" (default), then each brand (expandable) and each account with platform icon and status dot.
  - Nav: Home, Approvals (count badge), Activity, Briefs, Content, Calendar, Analytics, Manual queue (count badge), Accounts, Agents, Settings.
- **Top bar** also has the agents switch: "Agents running" / "Agents paused" (§5.3).
- The selected scope (all / brand / one account) filters every page.

### 13.2 Pages

| Page | Contents |
|---|---|
| **Home** (landing) | Mission control: *Needs your approval* (inline Approve / Edit / Veto), *Releasing automatically unless you veto* (countdowns), live *Agent activity* feed, agent status cards (what each agent is working on), then missed releases, reconnects, upcoming releases and follower totals. |
| **Approvals** | Full list: awaiting approval, in veto window, vetoed (with notes, waiting for agent), and the person's own drafts. Each shows the agent's rationale, plan of what will happen, and problems. Bulk approve. |
| **Activity** | Filterable log of every action (agent, person, rule, system), linked to the item. |
| **Briefs** | Requests to agents: create, see who claimed it, link to the resulting draft. |
| **Agents** | Agent cards (role, status, token, last seen), **Rules** grid (brand × platform), guardrails (min veto, daily cap, quiet hours), pause switch. |
| **Dashboard stats** (on Home) | Cards: follower totals and 28-day change per account, latest published posts with views so far, upcoming releases (next 7 days, with "PC must be on" marks), manual posts due, failures and accounts needing reconnect, quota left today. |
| **Content** | Studio-style table. Tabs: Videos, Shorts, Carousels, Drafts. Columns: thumbnail + title + description snippet, platforms (icons with per-platform state colour), release date, views, comments, likes (summed across platforms, expandable per platform). Row hover actions: Edit, Open on platform, Duplicate, Delete. Filters: brand, platform, state, date. Bulk select for confirm. |
| **Content detail** | Left: media preview, base title/description/tags. Right: one card per target account with its own caption/fields, validation problems, state, timeline, and stats once live. "Confirm" button at the bottom lists exactly what will happen ("Upload to YouTube A, scheduled 12 Dec 20:00; publish to Instagram A at 12 Dec 20:00 — PC must be on; prepare TikTok A kit"). |
| **Create wizard** | Steps, like Studio's upload dialog: 1 Files (drag-drop, probe, format detection) → 2 Details (title, description, tags, thumbnail) → 3 Accounts (pick brand or individual accounts; incompatible ones greyed with reason) → 4 Per-platform (tabs per account; caption inherits from base with "customise" toggle; live character counters) → 5 Schedule (Now / one time for all / per-account times; shows platform-held vs app-held) → 6 Review & Confirm (or Save as draft). |
| **Calendar** | Month and week views. Each post is a chip coloured by brand with platform icon. Drag to reschedule (asks to confirm). |
| **Analytics** | Per scope: followers over time, views over time, top posts table, per-platform breakdown. Period: 7/28/90 days, custom. |
| **Manual queue** | Kits for X and TikTok due or overdue, each with Copy text, Show file, Open site, Mark posted. |
| **Accounts** | Brands and accounts, connect/reconnect/disconnect, assign to brand, health and last sync. |
| **Settings** | General (time zone, port, start at login, theme), Platform apps (credentials), Agents (tokens, allowed media folders), Storage (library location, cleanup), Notifications, Backup, About. |
| **Setup guide** | Step-by-step for each platform (§16), with checkmarks that turn green as antro detects each step done. |

### 13.3 UX rules

- Times are always shown in the person's zone with the zone label ("20:00 Taipei").
- Every irreversible action (confirm, cancel a scheduled post, delete) shows exactly what will happen and needs one explicit click; no confirmation for drafts.
- Long operations show progress live via server-sent events.

---

## 14. Stats sync

- Account-level stats every 6 hours; per-post stats every hour for posts published in the last 48 hours, every 6 hours up to 28 days, daily up to 90 days, then stop.
- Posts made outside antro (e.g. uploaded in YouTube Studio) are imported read-only via `ListRecentPosts`, so the overview is complete.
- Sync respects quotas: YouTube reads cost 1 unit each and are batched (50 IDs per call); the sync skips if less than 2,000 units remain so uploads always have room.

---

### 14.1 As built in M5 (analytics)

- **Sources.** YouTube, Instagram and Facebook: account numbers every 6 hours (M1/M3), plus per-post numbers for published posts (`StatsSource.PostStats`) and, for YouTube only, a daily history of views and minutes watched from the YouTube Analytics API (`DailyReporter`, first sync reaches back 90 days, later syncs re-read the last 14 because YouTube corrects recent days). The Analytics API has its own quota, so it uses none of the Data API units. X and TikTok: only what the person types: followers per account (Analytics page, `POST /accounts/{id}/stats`) and views, likes and comments per post (Manual queue, M4). Agents cannot enter numbers.
- **Storage.** Everything goes into `stat_snapshot` (account-level rows have `remote_id ''`; daily history uses metrics `views_day` and `watch_minutes_day` at midnight UTC and is replaced on re-sync, never doubled). No new tables.
- **Report** (`GET /analytics?brand=&account=&days=`, also `GET /accounts/{id}/stats`, MCP `get_analytics` and `get_account_stats`, and a 28-day summary with top posts inside `GET /overview`): totals and a followers series for the scope, per-account and per-platform numbers, top 10 posts published in the period. An account's *views* are the period's daily views when the platform has a history (`views_kind: period`), otherwise the latest views of its posts to date (`posts_to_date`); the two are labelled differently on the page, not added up as if equal. Followers before an account's first reading are not invented for it; only the combined chart carries an account's first value backwards so a newly connected account does not look like a jump.
- **Period:** 7, 28, 90 days or 1 year (the API accepts 1 to 365). Custom date ranges and CSV export are not built.
- **Not built:** importing posts made outside antro (`Importer`), per-post history charts (only the latest numbers per post are shown), Instagram reach/impressions and Facebook page-level insights, derived daily views for Instagram and Facebook.

## 15. Reliability, logging, security

- Structured logs (`log/slog`, JSON) to daily files, kept 30 days. Tokens and secrets are never logged; request logs redact `access_token`, `Authorization` and `code`.
- Graceful shutdown waits up to 30 s for uploads to checkpoint.
- The database is backed up automatically once a day to `%APPDATA%\antro\backups` (7 kept).
- Server binds `127.0.0.1` only. Host/Origin checks on every request. CSRF tokens on dashboard writes. Agent tokens hashed (SHA-256) at rest.
- Secrets (app secrets, refresh tokens, Page tokens) are encrypted with DPAPI before they reach the database.

---

## 15.1 Self-update

antro keeps itself up to date from releases of its private GitHub repo. Only people the repo is shared with can download builds, which is the point.

**Pieces (modular, `internal/update`):**

| Piece | Interface | v1 implementation |
|---|---|---|
| Where builds come from | `Source`: `Latest(ctx) (Release, error)`, `Download(ctx, Release, io.Writer) error` | `GitHubReleases`: REST `GET /repos/{owner}/{repo}/releases/latest`, asset download through `/releases/assets/{id}` with `Accept: application/octet-stream`, authorised with the token below |
| How a build is installed | `Installer`: `Install(ctx, path string) error` | `Files`: rename the running `antro.exe` to `antro.old.exe` (Windows allows renaming a running exe), move `antro.new.exe` into place, then restart through the same path as the Restart button (graceful stop, then a detached start of the same exe path with the same arguments). The new copy retries the port for 30 s while the old one exits. The exe path is captured once at start, because the rename changes what the OS reports later. |
| When to install | `Policy` | Tell me (default, like Discord: download, show "Update ready" in the top bar, one click to install) / Auto when idle / Off (setting; decided 2026-12-05) |

**Build side:** a GitHub Actions workflow (`.github/workflows/release.yml`) runs on a `v*` tag: `go vet`, `go test`, cross-builds `antro.exe` (windows/amd64, version and release public key via `-ldflags`), signs `SHA256SUMS`, and publishes the release here and in the public releases repo (below). Cutting a release = **Run workflow** on the release workflow with a version (the run creates the tag), or pushing a `v*` tag.

**Access:** the token is optional: with none, antro reads releases anonymously, which works when releases are published to a public repo (see "Distribution" below). For a private repo it uses a fine-grained GitHub personal access token with **Contents: read-only** on this one repo, entered once in Settings → Updates and stored vault-sealed (`app_secret` `github-update-token`). Nothing else is needed on the PC; no GitHub login, no git.

**Checking:** one minute after start, then every 6 hours, plus a "Check now" button. Versions are semantic (`v0.2.0`); antro only moves forward, never to a pre-release unless the "include pre-releases" setting is on. A `dev` build (built locally) never updates itself.

**Installing safely:**
1. Download to `antro.new.exe` next to the running exe (via `.part`); verify its SHA-256 against `SHA256SUMS`. (Names end in `.exe` so Windows will run them.)
2. Smoke test: run `antro.new.exe version` (no console window) and require the expected version string.
3. Wait until idle: no upload in progress (from M2/M4 also: no app-held release or manual reminder due in the next 15 minutes), retrying every 5 minutes (Auto mode). In Ask-first mode, a header link "antro vX is ready · Install" leads to Settings → Updates and waits for **Install now**.
4. Copy `antro.db` to `backups\pre-vX.db` with `VACUUM INTO` (consistent while running; the new build may run migrations).
5. Swap and restart as above. The desktop shortcut and the sign-in Run key keep pointing at the same path, so nothing else changes.
6. The new copy confirms the update (history and activity log), and deletes `antro.old.exe` after it has run healthy for 10 minutes. Until then `antro rollback` (and a Settings button) puts the old exe and the pre-update database back; the rolled-back exe becomes `antro.bad.exe` and is deleted on the next start. A rolled-back version is not installed again automatically, only with **Install now**.

Update state (pending step, rollback step, skipped version, history) lives in `update-state.json` in the data folder rather than the database, because a rollback replaces the database. `[update] repo` in config.toml names the repo (default `EntropicEquanimity/antro`); `api_base` exists only for tests.

**Changed 2026-12-18:** the source repo becomes public and releases are published in it (plain `v*` tags, default `[update] repo` `EntropicEquanimity/antro`, empty `tag_prefix`); `antro-releases` keeps only the Pages site and the older `antro-v*` releases, up to `antro-v0.3.7` (a legacy `repo` setting naming it is switched automatically). The bridge that copied releases there was removed on 2026-12-19.

**Distribution (decided 2026-12-05): a public releases-only repo.** The source repo stays private. Its release workflow also publishes `antro.exe`, `SHA256SUMS` and `SHA256SUMS.sig` to the public repo `EntropicEquanimity/antro-releases` (an Actions secret `RELEASES_TOKEN` with Contents read/write on that repo), and antro reads that repo with no token by default (`[update] repo`). That repo is shared by antro and every offshoot (antro-studio, ...), so public tags are `<app>-v<semver>` (`antro-v0.2.0`, `studio-v0.1.0`; the private repo keeps plain `v*` tags and the workflow adds the prefix), releases are published with `--latest=false`, and clients never use `/releases/latest`: they list `/releases?per_page=100` and keep their own prefix (`[update] tag_prefix`, default `antro-`), skipping drafts and, unless opted in, pre-releases. Each app has its own signing key pair. Anyone with the link can download builds; no secrets live in the exe, so that's acceptable. Other options considered: an update server holding one token (a new `Source`), or adding people as collaborators.

**Signing:** because the downloads are public, each release signs `SHA256SUMS` with ed25519 (`tools/sign`, key in the `SIGNING_KEY` Actions secret). The public key is built into the exe from the `RELEASE_PUBKEY` Actions variable (`-X …/internal/update.PublicKey`). A build with a key refuses a release whose `SHA256SUMS.sig` is missing or doesn't verify, so tampering with the public repo can't push an update. Local builds have no key and don't require signatures. `antro release-key` prints a new pair for the one-time setup.

**Visible:** Settings → Updates shows current version, last check, latest release notes, mode, and history; the activity log records "updated antro v0.1.0 → v0.2.0".

## 16. One-time setup the person does (guided in-app)

1. **Google:** Google Auth Platform → External project, add yourself as test user → Desktop app client → enable YouTube Data API v3 and YouTube Analytics API → paste the client JSON on the Accounts page (or save it as `%APPDATA%\antro\google-client.json`) → Connect each channel.
2. **Meta:** for each brand create the Facebook Page → switch each Instagram to Creator or Business and link it to that Page → create a Meta developer app (Business) → add Facebook Login for Business and Instagram products → paste app ID/secret in antro → Connect (one login lists all Pages and Instagram accounts) → assign each to its brand.
3. **X and TikTok:** create the accounts on the platforms (for TikTok brand accounts, a Business account is fine), then add them in antro as manual accounts with their handles. No API setup.

---

## 17. Later (not in v1)

- X automation through the paid API (about $0.015 per post).
- TikTok automation through the Content Posting API (needs an audited app) or an approved third-party service.
- Instagram and Facebook Stories.
- Comment inbox.
- Tray icon and a Windows installer.
- Auto-generated per-platform captions from a base text with an AI agent (possible today via the MCP tools).

---

## 18. Testing

- **Unit tests** for the post state machine, scheduler decisions (time-zone and DST-free Taipei, missed releases), caption counting rules, validation per platform, permissions per actor.
- **Platform modules** tested against recorded HTTP fixtures (`httptest` server replaying real responses captured in M1), so tests run offline.
- **API tests** for every endpoint, including that each person-only endpoint returns 403 to an agent token.
- **End-to-end smoke test** (manual checklist, M1 and before each release): upload a private test video to each YouTube channel; publish and delete a test Reel on each Instagram and Facebook Page; schedule a Facebook video and cancel it.
- UI checked with Playwright screenshots of each page in light and dark.

---

## 19. Milestones

| # | Delivers | Done when |
|---|---|---|
| M0 | Repo skeleton, config, SQLite + migrations, DPAPI vault, `serve` with empty dashboard shell and `/health` | `antro serve` opens a styled empty dashboard. |
| M1 | YouTube module: connect both channels, upload private, schedule with publishAt, stats; verify quota cost. Plus desktop shortcut and start at sign-in. | A scheduled video goes public with the PC off. (Built; waiting on the person's Google setup to prove it live.) |
| U1 | Self-update (§15.1): release workflow, `internal/update`, Settings → Updates, token in vault, rollback | Pushing a `v*` tag updates antro on the PC by itself (or after "Install now"), and `antro rollback` restores the previous build. |
| M2 | Content items, posts, state machine, Create wizard, Content page, Content detail, Confirm | The person creates and schedules a YouTube video entirely from the UI. (Built 2026-12-05; replaces the M1 test upload.) |
| M3 | Meta modules: connect, Instagram Reels/carousels app-held, Facebook video/Reels/photos, insights; verify Reels scheduling and image upload route | A short goes to YouTube, Instagram and Facebook from one Confirm. (Built 2026-12-05; the verify items in `docs/meta-setup.md` still need a live run.) |
| M4 | Manual platforms: kits, Manual queue, toasts | X and TikTok kits appear on time and can be logged. (Built 2026-12-05; see §7.4 and §7.5 "As built in M4". The Windows toast is untested on a real PC.) |
| M5 | Analytics with all-accounts, brand and per-account scope (built); Calendar and imports of outside posts (not yet) | Overview shows all accounts. |
| M6 | HTTP API hardening, agent tokens, `antro mcp`, autonomy rules, veto windows, briefs, activity, Home/Approvals/Agents pages | An agent submits a post via MCP; under *Ask me* it waits, under *Auto unless I veto* it releases after the window; approve/veto is impossible from the agent. (Built 2026-12-05; see §12.1.) |
| M7 | Polish: session secret, setup guide, backups, notification bell and settings, docs (desktop shortcut and start at sign-in shipped early, with M1) | Fresh-PC setup works by following the in-app guide. (Built 2026-12-05; see §12.2.) |
| M8 | Optional Instagram release relay (§8.1 option C) | An Instagram Reel releases on time with the PC off. |

---

**Decided 2026-12-04:** agents are the main driver; release autonomy is per account with veto windows (§5.3).

**Build order (decided 2026-12-04; U1 added the same day):** M0 → M1 → **U1** (once M1 is verified live) → M2 → **M6** → M3 → M4 → M5 → M7 → M8. U1 comes first so every later milestone reaches the PC by itself. The agent features (tokens, MCP, release rules, veto windows, briefs, activity, Home and Approvals pages) come right after YouTube upload and the content flow work, because agents are the main driver. M6 starts with YouTube as its only auto platform; Meta, manual platforms and full analytics plug into it afterwards.

## 20. Open questions for the person

| # | Question | Recommendation |
|---|---|---|
| Q1 | Are both Instagram accounts already Creator or Business accounts? | Switch both to Creator (free, reversible) if not. |
| Q2 | Default port 7373 and data in `%APPDATA%\antro`. OK? | Yes. |
| Q3 | Missed app-held release (PC was off): publish late automatically, or wait for you? | Wait for you (as specced in §5.2). |
| Q4 | **Decided for M3 (recommendation a), verify live:** Instagram **image** posts and image carousels need a public image URL (Meta does not accept image bytes directly). Options: (a) briefly host images through the Facebook Page (upload unpublished photo, use its URL), (b) a free Cloudflare R2 bucket / tunnel, (c) video-only carousels for v1. | (a), no extra service; verify in M3, fall back to (b). |
| Q5 | Should antro add `#Shorts` to YouTube Short descriptions? | No; YouTube detects Shorts by format. |
| Q6 | Agent media folders: allow the Videos folder and `D:\`? | Yes, editable later. |
| Q7 | Default upload concurrency (1 per platform, 2 total). OK on your connection? | Yes. |
| Q8 | Instagram releases with the PC off: which option from §8.1? | A in v1, add C (free release relay) in M8. |
| Q9 | Starting autonomy rules: brand A *Ask me*, brand B *Auto unless I veto* with 12 h window, min window 1 h, daily cap 3 per account? | **Decided 2026-12-04: yes, for now.** Expected to change after use; rules and guardrails are configurable (§3.2). |
| Q10 | Since agents are the main driver, should M6 (agents, rules) move earlier, right after M2? | **Decided 2026-12-04: yes.** See build order in §19. |
| Q11 | Agent roles to plan for: researcher (topics, scripts), editor (finished media), publisher (posts, captions, schedule)? antro treats them alike; roles are labels. | **Decided 2026-12-04: yes, for now.** Roles are data (§3.2). |

---

## Sources

- YouTube quota: https://developers.google.com/youtube/v3/determine_quota_cost
- Instagram content publishing and resumable uploads: https://developers.facebook.com/docs/instagram-platform/content-publishing/ , https://developers.facebook.com/documentation/instagram-platform/content-publishing/resumable-uploads
- Instagram publishing limit: https://developers.facebook.com/docs/instagram-platform/instagram-graph-api/reference/ig-user/content_publishing_limit
- Facebook Reels publishing: https://developers.facebook.com/docs/video-api/guides/reels-publishing , https://developers.facebook.com/docs/graph-api/reference/page/video_reels
- Google OAuth "Testing" 7-day refresh token expiry: https://groups.google.com/g/adwords-api/c/Z_kihrf6VCE
- Approved plan: https://claude.ai/artifact/DVUzYAPYBmc11XdLbA78vJ
