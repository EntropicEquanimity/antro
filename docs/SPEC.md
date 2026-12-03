# antro: specification

Status: **draft for review**. No app code is written until this spec is approved.
Date: 2026-12-04. Owner: Entropy. Time zone for everything the person sees: Asia/Taipei (UTC+8).

---

## 1. What antro is

antro is a program that runs on the person's Windows PC and acts as a command post for all of their social media accounts. It is one Go executable that serves:

- a **browser dashboard** at `http://127.0.0.1:7373`, laid out like YouTube Studio's channel management pages;
- a **local HTTP API** that does everything the dashboard does;
- an **MCP wrapper** (`antro mcp`) so AI agents can use that API as tools.

It publishes automatically to **YouTube, Instagram and Facebook** through their free official APIs, and prepares posts for **X and TikTok**, which the person posts by hand and then logs. Running cost is $0.

### 1.1 Goals

1. One place to see every account: followers, recent posts, views, and what is scheduled.
2. One flow to publish a piece of content to many accounts, with per-platform captions and settings.
3. Scheduled releases, held by the platform wherever the platform supports it, so the PC can be off at release time.
4. AI agents can research what is performing and **create drafts**, but nothing goes out until the person presses Confirm.
5. Adding an account is a sign-in. Adding a platform is one new module.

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
| **Confirm** | The person's explicit action that turns drafts into uploads/schedules. Only a person can confirm. |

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

### 3.2 Processes and commands

| Command | What it does |
|---|---|
| `antro serve` | Runs the server, scheduler and stats sync. Default command. |
| `antro mcp` | Runs the MCP server on stdio; talks to a running `antro serve`. |
| `antro install-startup` / `uninstall-startup` | Adds/removes a shortcut in the Windows Startup folder so `serve` runs at login. |
| `antro backup <path>` | Copies the database (online backup API) and config. Media is not copied. |
| `antro version` | Prints version. |

The tray icon is not in v1; `serve` opens the dashboard in the default browser on first start and can be stopped from Settings → "Stop antro".

### 3.3 Folders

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
               notes, created_by (person|agent:<name>), created_at, updated_at
media          id, item_id, position, path, filename, bytes, sha256, mime,
               width, height, duration_ms, role (main|thumbnail|carousel_slide)
post           id, item_id, account_id, state (see §5), schedule_mode (now|platform|app|manual),
               release_at, caption, title, settings_json (platform-specific target fields),
               platform_post_id, permalink, error, attempts, confirmed_at, published_at,
               created_by, created_at, updated_at
post_event     id, post_id, at, from_state, to_state, actor (person|agent:<name>|system), message
upload_session post_id, platform_session_url_or_id, bytes_sent, updated_at   (for resuming uploads)
stat_snapshot  id, account_id, post_id (nullable), at, metric, value     (followers, views, likes, comments, shares, saves, reach, watch_time_min)
api_usage      platform, account_id, day (platform's reset day), units_used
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

| State | Meaning |
|---|---|
| DRAFT | Editable by person or agent. Nothing has touched a platform. |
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

- **Only a person can move a post out of DRAFT.** The API enforces this by token type (§11.2), not just by the UI.
- Editing a post after Confirm is allowed while the platform allows it (e.g. YouTube title/description/publishAt can be changed while private-scheduled). The change is applied with the same Confirm step.
- A content item's posts are independent: one failing does not block the others.
- **Missed releases.** If antro was off when a QUEUED_APP post's time passed, on start it does **not** publish late on its own. It marks the post "Missed", shows a banner, and the person chooses Publish now / Reschedule / Cancel. (Open question Q3.)
- Retries: network errors and 5xx retry automatically 3 times with backoff (1 min, 5 min, 15 min). Auth errors mark the account `needs_reauth` and fail the post with a "Reconnect" button. Validation and policy errors never auto-retry.

---

## 6. Platform module interface

Each platform is a Go package under `internal/platform/<name>` implementing:

```go
type Platform interface {
    ID() string                         // "youtube", "instagram", ...
    Mode() Mode                         // Auto or Manual
    Capabilities() Capabilities         // formats, schedule kinds, limits, caption rules

    // Accounts
    BeginConnect(ctx, redirectURL string) (authURL string, state string, err error)
    FinishConnect(ctx, state, code string) ([]AccountInfo, Credentials, error)
    RefreshCredentials(ctx, *Credentials) error
    AccountProfile(ctx, Account) (Profile, error)   // name, avatar, follower count

    // Publishing (Auto only; Manual returns ErrManual)
    Validate(ctx, Post, []Media) []Problem           // run at draft time and at Confirm
    Upload(ctx, Post, []Media, Progress) (Result, error)        // for platform-held or immediate
    Publish(ctx, Post) (Result, error)                           // for app-held at release time
    UpdateScheduled(ctx, Post) error
    CancelScheduled(ctx, Post) error

    // Manual helper
    PrepareManual(Post, []Media) ManualKit           // text to copy, files to drag, deep link, checklist

    // Stats
    SyncAccountStats(ctx, Account) ([]Snapshot, error)
    SyncPostStats(ctx, Account, []Post) ([]Snapshot, error)
    ListRecentPosts(ctx, Account, since time.Time) ([]RemotePost, error)  // imports posts made outside antro
}
```

`Capabilities` drives the UI: which formats an account can receive, which schedule modes it offers, caption length, hashtag limits, and file constraints. The publish form is generated from it, so a new platform needs no UI code beyond an optional icon.

---

## 7. Platforms

Values marked **(verify)** come from current docs but must be checked against the live API in milestone M1, because sources disagree.

### 7.1 YouTube (auto)

- **API:** YouTube Data API v3 (`videos.insert` resumable upload, `videos.update`, `thumbnails.set`, `playlistItems.insert`, `channels.list`), YouTube Analytics API v2 for views and watch time.
- **Setup once:** one Google Cloud project, YouTube Data API v3 and YouTube Analytics API enabled, OAuth client of type "Desktop app", consent screen **External** and published **In production** (an app left in "Testing" has its refresh tokens expire after 7 days). The app stays unverified; the person clicks through the "unverified app" warning once per channel. Scopes: `youtube.upload`, `youtube.readonly`, `yt-analytics.readonly`, plus `youtube.force-ssl` for editing scheduled videos.
- **Sign-in:** OAuth loopback redirect to `http://127.0.0.1:7373/oauth/google/callback`. One sign-in per channel; if a Google account owns several channels (brand accounts), the person picks the channel in Google's chooser.
- **Formats:** long video and Short. A Short is a vertical (9:16) or square video up to 3 minutes; YouTube decides "Short" from the file, antro adds `#Shorts` to the description only if the person enables it. Carousels: not supported (YouTube community posts have no API).
- **Target fields:** title (≤100 chars), description (≤5000), tags, category, privacy (public/unlisted/private), release time, made for kids (required yes/no), contains synthetic/altered content (yes/no), playlist(s), custom thumbnail (long videos), notify subscribers, license, default language.
- **Scheduling:** platform-held. Upload as `private` with `status.publishAt`; YouTube makes it public at that time.
- **Quota:** default 10,000 units/day per Google Cloud project, reset at midnight Pacific. `videos.insert` cost is listed as **1,600 units (verify)**; some copies of Google's calculator show 100. At 1,600, the project allows about 6 uploads a day across both channels, which is enough for the planned volume. antro tracks units in `api_usage`, shows "uploads left today", and blocks Confirm with a clear message when the next upload would exceed the quota (it offers to schedule the upload for after the reset). Quota extension can be requested free from Google if needed.
- **Stats:** subscribers, total views (`channels.list`); per-video views, likes, comments (`videos.list`); watch time and views over time (Analytics API).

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
| `POST /content` | Create content item (draft) | yes |
| `GET /content/{id}` | Item with media and posts | yes |
| `PATCH /content/{id}` | Edit item (only while all its posts are DRAFT, for agents) | yes (drafts only) |
| `POST /content/{id}/media` | Add media by local file path or multipart upload | yes |
| `DELETE /content/{id}` | Delete item and its draft posts | person only |
| `POST /content/{id}/posts` | Add targets (accounts) as draft posts | yes |
| `PATCH /posts/{id}` | Edit a post's target fields | yes (DRAFT only) |
| `POST /posts/{id}/validate` | Run platform validation, returns problems | yes |
| `POST /content/{id}/confirm` | Confirm selected draft posts | **person only** |
| `POST /posts/{id}/cancel`, `/retry`, `/mark-posted` | Lifecycle actions | **person only** |
| `GET /posts?state&account&from&to` | Posts list (calendar, queue) | yes |
| `GET /posts/{id}/events` | Timeline | yes |
| `GET /usage` | API quota usage per platform | yes |
| `GET /events/stream` | Server-sent events for live progress | dashboard only |
| `GET /health` | Liveness and version | yes |

Errors: `{ "error": { "code": "quota_exceeded", "message": "...", "details": {...} } }` with an HTTP status that matches.

### 11.2 Who can do what

- **Dashboard (person):** session cookie, set when the dashboard is opened from the PC (same-origin, `SameSite=Strict`, CSRF token on writes). Full rights.
- **Agent tokens:** created in Settings → Agents, named per agent, shown once, stored hashed. Sent as `Authorization: Bearer`. An agent token **can never** confirm, cancel, retry, mark posted, delete, connect accounts, or change settings. These endpoints return `403 person_required` for agent tokens regardless of request content.
- Every write records the actor (`person` or `agent:<name>`), and agent-created drafts carry a badge in the UI.

---

## 12. MCP wrapper

`antro mcp` is a stdio MCP server. It reads the agent token from `ANTRO_TOKEN` and the server address from `ANTRO_URL` (default `http://127.0.0.1:7373`). It is a thin translation layer: each tool is one or two API calls, so the API stays the single source of truth.

| Tool | Does |
|---|---|
| `list_accounts` | Accounts by brand, status, capabilities |
| `get_overview` | Cross-account summary for a period |
| `get_account_stats` | Time series for one account |
| `list_content` / `get_content` | Browse items and their posts |
| `list_posts` | Upcoming, published, failed, by account or date |
| `create_draft` | Content item + media path(s) + target accounts + per-platform fields, in one call |
| `update_draft` | Edit a draft item or draft post |
| `validate_draft` | Platform checks; returns problems to fix |
| `get_usage` | Quota left today |

There is deliberately **no** confirm/publish tool. `create_draft` returns the dashboard link for the person to review and confirm.

Media paths given by agents must be inside allowed folders (setting; default: the person's Videos folder and `D:\`), to stop an agent from attaching arbitrary files.

---

## 13. Dashboard UI

Modelled on YouTube Studio's channel pages, then adapted for many accounts. Light and dark theme follow the OS.

### 13.1 Layout

- **Top bar:** antro logo, search (content titles, captions), notifications bell, **Create** button (Upload video / Create Short / Create carousel).
- **Left sidebar:**
  - **Account switcher** at the top, like Studio's channel avatar: "All accounts" (default), then each brand (expandable) and each account with platform icon and status dot.
  - Nav: Dashboard, Content, Calendar, Analytics, Manual queue (with a count badge), Accounts, Settings.
- The selected scope (all / brand / one account) filters every page.

### 13.2 Pages

| Page | Contents |
|---|---|
| **Dashboard** | Cards: follower totals and 28-day change per account, latest published posts with views so far, upcoming releases (next 7 days, with "PC must be on" marks), manual posts due, failures and accounts needing reconnect, quota left today. |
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

## 15. Reliability, logging, security

- Structured logs (`log/slog`, JSON) to daily files, kept 30 days. Tokens and secrets are never logged; request logs redact `access_token`, `Authorization` and `code`.
- Graceful shutdown waits up to 30 s for uploads to checkpoint.
- The database is backed up automatically once a day to `%APPDATA%\antro\backups` (7 kept).
- Server binds `127.0.0.1` only. Host/Origin checks on every request. CSRF tokens on dashboard writes. Agent tokens hashed (SHA-256) at rest.
- Secrets (app secrets, refresh tokens, Page tokens) are encrypted with DPAPI before they reach the database.

---

## 16. One-time setup the person does (guided in-app)

1. **Google:** create a Google Cloud project → enable YouTube Data API v3 and YouTube Analytics API → OAuth consent screen External, add the person as user, publish to Production → create OAuth client "Desktop app" → paste ID/secret in antro → Connect each channel.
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
| M1 | YouTube module: connect both channels, upload private, schedule with publishAt, stats; verify quota cost | A scheduled video goes public with the PC off. |
| M2 | Content items, posts, state machine, Create wizard, Content page, Content detail, Confirm | The person creates and schedules a YouTube video entirely from the UI. |
| M3 | Meta modules: connect, Instagram Reels/carousels app-held, Facebook video/Reels/photos, insights; verify Reels scheduling and image upload route | A short goes to YouTube, Instagram and Facebook from one Confirm. |
| M4 | Manual platforms: kits, Manual queue, toasts | X and TikTok kits appear on time and can be logged. |
| M5 | Dashboard, Calendar, Analytics with all-accounts and per-account scope; imports of outside posts | Overview shows all accounts. |
| M6 | HTTP API hardening, agent tokens, `antro mcp` | An agent creates a draft via MCP; Confirm is impossible from the agent. |
| M7 | Polish: setup guide, backups, startup shortcut, notifications settings, docs | Fresh-PC setup works by following the in-app guide. |

---

## 20. Open questions for the person

| # | Question | Recommendation |
|---|---|---|
| Q1 | Are both Instagram accounts already Creator or Business accounts? | Switch both to Creator (free, reversible) if not. |
| Q2 | Default port 7373 and data in `%APPDATA%\antro`. OK? | Yes. |
| Q3 | Missed app-held release (PC was off): publish late automatically, or wait for you? | Wait for you (as specced in §5.2). |
| Q4 | Instagram **image** posts and image carousels need a public image URL (Meta does not accept image bytes directly). Options: (a) briefly host images through the Facebook Page (upload unpublished photo, use its URL), (b) a free Cloudflare R2 bucket / tunnel, (c) video-only carousels for v1. | (a), no extra service; verify in M3, fall back to (b). |
| Q5 | Should antro add `#Shorts` to YouTube Short descriptions? | No; YouTube detects Shorts by format. |
| Q6 | Agent media folders: allow the Videos folder and `D:\`? | Yes, editable later. |
| Q7 | Default upload concurrency (1 per platform, 2 total). OK on your connection? | Yes. |

---

## Sources

- YouTube quota: https://developers.google.com/youtube/v3/determine_quota_cost
- Instagram content publishing and resumable uploads: https://developers.facebook.com/docs/instagram-platform/content-publishing/ , https://developers.facebook.com/documentation/instagram-platform/content-publishing/resumable-uploads
- Instagram publishing limit: https://developers.facebook.com/docs/instagram-platform/instagram-graph-api/reference/ig-user/content_publishing_limit
- Facebook Reels publishing: https://developers.facebook.com/docs/video-api/guides/reels-publishing , https://developers.facebook.com/docs/graph-api/reference/page/video_reels
- Google OAuth "Testing" 7-day refresh token expiry: https://groups.google.com/g/adwords-api/c/Z_kihrf6VCE
- Approved plan: https://claude.ai/artifact/DVUzYAPYBmc11XdLbA78vJ
