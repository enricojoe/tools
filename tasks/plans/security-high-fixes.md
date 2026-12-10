# Security: fix the high-priority backend findings

Source: the backend security review of 2026-12-10 (golang-security skill, govulncheck, gosec, `go test -race`).
High findings fixed here:

1. **QR decode decompression bomb.** A 0.44 MB PNG claiming 20000×20000 px costs ~800 MB to decode (proven with a scratch test).
2. **No request body limit on JSON endpoints.** `ShouldBindJSON` reads the whole body into memory.
3. **Session logs are public.** Any visitor can read every Pomodoro and Stopwatch label, delete every stopwatch run, and fill the `pomodoro_sessions` table.

Decision (owner, 2026-12-10): #3 becomes **per-browser sessions**: an anonymous random ID in an HttpOnly cookie, and each browser sees and deletes only its own sessions. No accounts.

Status (2026-12-10): approved with the default choices (24 MP limit, ownerless Pomodoro rows hidden rather than deleted, track D included). Tracks A–D started in parallel worktrees.

Change during execution (2026-12-10, track A review): a 3 KB truncated progressive 6000×4000 JPEG still allocates 343 MB in `image.Decode` (coefficient blocks, ~14–16 B/px), and waiting for a decode slot had no time limit. Track A now uses a **16 MP** limit, **1 decode at a time**, and a **5 s wait, then 503 + Retry-After**. Uploaded files are not shrunk in the browser (only camera frames are), so photos over 16 MP get a 400. Follow-up: shrink uploads before sending (frontend branch).

Progress:
- A: **done.** Re-review approved. Verified live: bomb → 400 in 2 ms; real QR → 200; 15 MP image → 422 in about 1.1 s; 8 sent at once decode one at a time, and those waiting more than 5 s get 503. Main thread fixed the review nits (Retry-After is now computed from the timeout; worst-case comment says 300–450 MB). Follow-up (frontend): on 503 the camera reader should keep scanning, as it does on 422.
- B: **done.** Reviewed (approved, low: limit is opt-in per group, so a comment was added in `router.go`); verified live: 70 KB normal and chunked bodies → 413, normal bodies OK, 1 MB upload to `/qr/decode` not 413.
- C: built. Verified live: two browsers are isolated; cross-owner DELETE → 404; cookie flags correct (Secure with `X-Forwarded-Proto: https`); cookie not in logs; Postgres tests pass on the throwaway DB. Review: no IDOR, changes needed:
  - stopwatch global-cap eviction can be triggered with fake owners (the comment and README must not claim isolation; the real fixes are D plus moving stopwatch to Postgres later);
  - 415 for non-JSON POSTs;
  - Recovery logs the Cookie header;
  - a note that Down is a one-way privacy downgrade;
  - document cookie tossing as a known risk.
  Rework done. Verified live: Postgres tests pass; migration 00002 down then up works; text/plain and form POSTs → 415 with no cookie; JSON with charset → 201; access log kept. **Done:** re-review approved. Main thread: recovery passes on a wrapped `http.ErrAbortHandler` (`errors.Is`); gosec G124 on the cookie documented with `#nosec` (Secure follows the scheme on purpose).
- D: built. Review: changes needed:
  - group IPv6 by /64 and cap tracked keys at 100k;
  - startup warning when `TRUSTED_PROXIES` is empty;
  - placeholder subnet in the docs;
  - docs on trusting only Traefik's /32;
  - read the clock inside the lock;
  - reject /0 prefixes.
  Rework done. Verified live: the 11th save from one IP → 429 + Retry-After; a forged X-Forwarded-For is ignored without trusted proxies; GETs are not limited; `0.0.0.0/0` stops startup; a warning is logged when the setting is empty; with a trusted proxy, X-Forwarded-For is used. **Done:** re-review approved. Main thread: config also rejects IPv4-mapped catch-alls (`::ffff:0.0.0.0/96`), with a test.

One fix per branch and worktree, so each is a small PR that can be reverted on its own (golang-security "audit mode").

| Track | Branch | Finding | Depends on |
| ----- | ------ | ------- | ---------- |
| A | `backend/fix/qr-decode-image-limits` | #1 | none |
| B | `backend/fix/request-body-limits` | #2 | none |
| C | `backend/fix/per-browser-sessions` | #3 (read / delete isolation) | none (rebase after B merges: both touch `router.go`) |
| D | `project/fix/session-write-rate-limit` | #3 (table growth / spam) | none (rebase after C) |

D is `project/*` because it also changes deploy config and docs (`TRUSTED_PROXIES`). A cookie alone can't stop spam: a client can simply drop it and get a new ID.

## Agents and skills

| Role | Agent | Skills it loads | Output it must return |
| ---- | ----- | --------------- | --------------------- |
| Implement A–D (one agent per track, run in parallel, `isolation: "worktree"`) | `go-gin-backend-architect` | `cc-skills-golang:golang-security` (coding mode), `cc-skills-golang:golang-testing`; C adds `golang-database`; D adds `golang-concurrency` and `golang-dependency-management` | Worktree path and branch; files changed; `go test -race ./...` and `go vet ./...` output; anything that differed from this plan. No commits. |
| Independent security review per track (fresh context, sees only the diff and this plan) | `general-purpose` | `cc-skills-golang:golang-security` (review mode) | Findings as `file:line`, severity (DREAD), failure scenario, suggested fix; or "none". |
| Final verification and README | main thread | none | Runs the checks in "Verify" below and reports them to the owner. |

Handoff rules for every implementer prompt: the track's section of this plan, the branch name, the repo conventions (kebab-case branch off `main`, no commits, update README in the same branch, never edit `.env`), and the return format above. Before starting, read `tasks/lessons/git.md` and `tasks/lessons/infrastructure.md`.

If a reviewer finds a real issue, send it back to the same implementer (SendMessage) and repeat the review. Stop after 3 rounds and ask the owner.

---

## Track A: QR decode image limits (#1)

Branch `backend/fix/qr-decode-image-limits`, files `internal/handler/qr_decode.go`, `internal/handler/qr_decode_test.go`, README.

- [x] Read the size first: `image.DecodeConfig(f)`, reject when width or height is ≤ 0 or `width*height > maxImagePixels` (const `24_000_000`, about 6000×4000: fits a 12 MP phone photo, rejects bombs). Compute in `int64`. Return `400 "image must be at most 24 megapixels"`. _(Done with 16 MP after review; see "Change during execution".)_
- [x] `f.Seek(0, io.SeekStart)` (multipart.File is an `io.Seeker`), then `image.Decode` as before.
- [x] Limit how many decodes run at once: a package-level `chan struct{}` semaphore of size 2. Acquire with `select` on `c.Request.Context().Done()`; if the client leaves, return without decoding. Worst-case memory is then 2 × (24 MP × 8 B RGBA64 + the gozxing luminance copy), about 450 MB. _(Done with 1 slot and a 5 s wait, then 503, after review.)_
- [x] Tests: a hand-built PNG that is only a signature plus an IHDR claiming 100000×100000 (valid CRC, no pixel data) → 400, and quick because no pixels are allocated. The same for GIF (logical screen size) and JPEG (SOF0 header). Existing decode tests still pass; a 6000×4000 image is accepted.
- [x] README: in the API table, `/api/qr/decode` → "up to 10 MB and 24 megapixels". Progress → Foundation: "Upload limits on QR decode (size, megapixels, concurrency)". _(Done with 16 megapixels and 503 in the API row.)_

## Track B: request body limits (#2)

Branch `backend/fix/request-body-limits`, files a new `internal/middleware/bodylimit.go` (+ test), `internal/router/router.go`, `internal/handler/{qr,pomodoro,stopwatch}.go`, a small shared bind helper, README.

- [x] Middleware `BodyLimit(n int64) gin.HandlerFunc`: `c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, n)`.
- [x] Router: register the JSON routes in a group with `BodyLimit(64 << 10)`. `/qr/decode` stays outside that group and keeps its own 11 MB limit in the handler. (The largest real JSON body, 1000 laps, is about 10 KB.)
- [x] Helper `bindJSON(c, &req) bool`: if `errors.As(err, *http.MaxBytesError)` → `413 {"error": "request body too large"}`, otherwise the existing 400 "invalid JSON body". Use it in QR, Pomodoro and Stopwatch create.
- [x] Tests: a 65 KB body on each POST route → 413; normal bodies still succeed; `/qr/decode` still accepts a 5 MB image.
- [x] README: add `413` to the three POST rows in the API table. Progress → Foundation: "Request body size limits".

## Track C: per-browser sessions (#3)

Branch `backend/fix/per-browser-sessions`. The frontend needs no change: `fetch` is same-origin, so it sends the cookie, and the Vite dev proxy forwards it (checked in `frontend/src/api/*.ts`, `vite.config.ts`).

Design:

- New `internal/owner` package with middleware:
  - Cookie `tools_sid`: 128-bit `crypto/rand` hex. `HttpOnly`, `SameSite=Lax`, `Path=/api`, `Max-Age` 1 year.
  - `Secure` when the request is HTTPS (`c.Request.TLS != nil` or `X-Forwarded-Proto: https` from Traefik), so local `http://localhost` still works. A spoofed header only affects the sender's own cookie.
  - A missing or malformed value (not exactly 32 lowercase hex) gets a new ID.
  - The owner key stored and compared is `hex(sha256(cookie))`, so a database leak doesn't hand out working cookies. `owner.From(c)` returns it.
- CSRF: `SameSite=Lax` keeps cross-site `POST`/`DELETE` from carrying the cookie. The JSON body requirement (B) is a second layer.
- Pomodoro:
  - Migration `00002_add_pomodoro_owner.sql`: `owner_id TEXT NOT NULL DEFAULT ''`, index `(owner_id, completed_at)`, and drop the old `completed_at` index.
  - Existing rows keep `''` and are no longer visible to anyone. **Not deleted** (no destructive migration). The owner can remove them later through a migration if wanted.
  - `Repository.Add(ctx, owner, s)` and `Between(ctx, owner, from, to)` add `WHERE owner_id = $1`. The in-memory `Store` gets the same filter.
- Stopwatch (in memory):
  - `Session.OwnerID`; `List(owner, limit)`; `Delete(owner, id)` returns false for someone else's session, so the handler answers 404 and doesn't reveal whether the ID exists.
  - Cap each owner at 200 runs as well as the global 1000, so one browser can't push everyone else's runs out.
- Responses never include the owner ID.

Steps:

- [x] `internal/owner` middleware + tests: issues a cookie, reuses a valid one, replaces a malformed one, sets the right flags, and `Secure` only over HTTPS.
- [x] Migration 00002 + `postgres.go` queries + `postgres_test.go` (load `golang-database`: parameterized queries, no N+1).
- [x] Pomodoro / stopwatch repositories, `Store`s and handlers take the owner; router applies the middleware to the `/pomodoro` and `/stopwatch` routes only.
- [x] Tests: two cookie jars — B can't see A's sessions; B deleting A's run → 404 and the run is still there; a request without a cookie gets one and an empty list.
- [x] README:
  - the Pomodoro and Stopwatch sections say history is kept per browser, and clearing cookies starts it fresh;
  - API rows mention the cookie;
  - the migration is listed;
  - Progress → Foundation: "Per-browser session isolation".

## Track D: rate limit on session writes (#3, growth)

Branch `project/fix/session-write-rate-limit`.

- [x] `TRUSTED_PROXIES` config (comma-separated CIDRs, default empty, meaning "trust none"): call `r.SetTrustedProxies(...)` so `c.ClientIP()` is the real client behind Traefik and can't be spoofed with `X-Forwarded-For` when the setting is empty.
- [x] Per-IP limiter (`golang.org/x/time/rate`, about 30 writes/min with a burst of 10) on `POST /pomodoro/sessions`, `POST /stopwatch/sessions` and `DELETE /stopwatch/sessions/:id`. Over the limit → `429` with `Retry-After`.
  - Limiter map behind a mutex.
  - Entries idle for 10 minutes are cleaned up by a goroutine that stops on server shutdown (load `golang-concurrency`).
- [x] Tests: the 11th quick write → 429; a different IP isn't affected; entries are cleaned up; `-race` clean.
- [x] Config tests; `.env.example`, `deploy/README.md` (set `TRUSTED_PROXIES` to the Traefik network's subnet, with how to find it), README API rows (429), Progress → Foundation.

---

## Verify (main thread, per track, before reporting)

- [x] `go vet ./...`, `go test -race ./...`, `gosec ./...` (only the known lorem G404 false positives left), `govulncheck ./...` (no new findings).
- [x] Run the server against the local DB (`backend/run.sh`) and check with curl: _(Done: a server built from each worktree against a throwaway PostgreSQL container, not `run.sh` with the remote DB in `.env`.)_
  - A: the 0.44 MB 20000×20000 bomb PNG → 400 in milliseconds, with no memory spike; a real QR photo still decodes.
  - B: `head -c 70000` of JSON to `/api/qr` → 413.
  - C: two cookie jars (`curl -c/-b`) see only their own sessions; a cross-owner DELETE → 404; the `Set-Cookie` flags are correct.
  - D: a burst of POSTs → 429 after the burst.
- [ ] Frontend smoke test (C): `npm run dev`, save a Pomodoro and a Stopwatch run, reload, and they're still there; a private window shows none. _(Not done: no browser run; the curl two-cookie-jar checks and the frontend code check (same-origin `fetch`, `Content-Type: application/json`) stood in for it.)_
- [x] README updated in each branch; Progress "Working On" lists the track while it's in progress. _(README updated in each branch; items went straight to Foundation, "Working On" was not used.)_

## Merge order

A → B → C → D. Each branch is created off `main` now; C and D are rebased on `main` after the one before them merges, because they touch `router.go`. Nothing is committed until the owner says so.

## Not in this plan (medium/low from the review)

- #4 server `ReadTimeout` / `WriteTimeout` / `IdleTimeout`. B caps body size but not slow senders, so this is the natural next step.
- #6 raise the `go` directive to `1.26.11`.
- #7 security headers.
- #8 `quic-go` bump.
- #9 `DB_SSLMODE=verify-full`.
- #10 `#nosec` comments for lorem.

## Result

All four tracks are built, reviewed (each security review approved, A, C and D after one rework round), verified and **merged** (2026-12-10), in order:

| Track | PR | Merge commit |
| ----- | -- | ------------ |
| A: QR decode image limits | #41 | `79e154d` |
| B: request body limits | #42 | `d9148c5` |
| C: per-browser sessions | #43 | `0bf698b` |
| D: session write rate limit | #44 | `3f80601` |

Before each of B, C and D merged, the latest `main` was merged into its branch, tested and passed CI (no force-pushes). The real conflicts were in `router.go`:
- B and C each moved the session POSTs into a different group, which would have registered them twice (gin panics on that). They are now one `private` group: body limit, then JSON check, then cookie. `/api/qr` stays in `jsonAPI`.
- D was reapplied on top of the merged router: `New(db, staticDir, trustedProxies) (*gin.Engine, error)`, `SetTrustedProxies`, and `writeLimit` on the three write routes. Its test helper now sends `Content-Type: application/json`, because the JSON check runs before the limiter.
- README rows were merged so the session endpoints list `413`, `415` and `429`.

End-to-end check of all four together on a throwaway PostgreSQL before the last merge:
- bomb PNG → 400; real QR → 200;
- 70 KB bodies → 413; `text/plain` → 415;
- two browsers isolated;
- burst of saves → 429.

The branches and worktrees were deleted after merging.

Final checks on every branch: `gofmt` clean, `go vet` clean, `go test -race` all ok. Postgres tests ran against a throwaway local container (`TEST_DATABASE_URL`), not the remote DB in `backend/.env`. gosec shows only the known baseline (lorem G404 ×2, `db.Close` G104). govulncheck shows only the known baseline of 21 (stdlib go1.26.2 + quic-go), with nothing new from `golang.org/x/time`.

Left open (accepted residual risk or follow-ups):
- Stopwatch runs can still be evicted by a flood with many IPs and fake owners. Real fix: move Stopwatch to PostgreSQL.
- When the limiter's table is full (100k clients), new clients get 429 for as long as an attacker keeps it full. Option: a shared overflow bucket and/or a global write limit.
- Cookie tossing from a sibling subdomain (documented); some trailing nits from the reviews (sweep-throttle test, access log shows 200 for panics after the response has started).
- Frontend: camera reader should keep scanning on 503; shrink large photos in the browser before uploading.
- Medium/low items from the original review (timeouts, Go version, headers, quic-go, sslmode, lorem `#nosec`).
- Deploy: set `TRUSTED_PROXIES` in the server's `.env` before the next release, or every visitor shares one rate limit.
- Existing Pomodoro rows: hidden by C; purge later through a migration if wanted.


