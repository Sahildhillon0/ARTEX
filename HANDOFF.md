# ARTEX handoff (2026-12-28)

## What this is
Local install of the user's fork **`Sahildhillon0/ARTEX`** (`/home/zenithra/ARTEX`, upstream clone was not used) with two additions requested by the user:

1. **Anthropic Claude subscription (Pro/Max) sign-in** (OAuth PKCE, code-paste) so ARTEX can use a Claude subscription instead of a pasted API key — implemented to match `Sahildhillon0/nixxa-harness` D-136 behavior.
2. **OpenCode Go (opencode.ai) provider option** so a user can paste an OpenCode Go API key, have ARTEX fetch available models, and pick one.

All changes are **uncommitted** on the fork working tree.

## Current runtime state
- ARTEX stack is running via Docker Compose from `/home/zenithra/ARTEX`.
- Health: `http://127.0.0.1:8899/api/health` -> `{"ok":true}` (verified after last rebuild).
- Port remap (because host `8787` was occupied): `127.0.0.1:8899 -> 8787` (console/API), `127.0.0.1:8898 -> 8788` (recording proxy). See `docker-compose.override.yml`.
- Images built locally: `artex:local`, `artex-runner:local`, `artex-worker:local`, `artex-egress-proxy:local` (+ `postgres:16-alpine`).

### Access
- Console: http://127.0.0.1:8899
- Login: username `ARTEX`, password `TestPass1234!` (reset during this session with `./reset-password.sh -m docker -p 'TestPass1234!' -y`).
- Data persists in Docker volume `artex_pgdata` and `./data`, `./keys`, `./skills`.

### Public tunnel (ephemeral)
- A quick Cloudflare tunnel was started (no account, no uptime guarantee): `https://questionnaire-finals-lamb-looking.trycloudflare.com` -> `http://127.0.0.1:8899`.
- It was running as `cloudflared tunnel --url http://127.0.0.1:8899` (PID observed earlier: 572699, log `/tmp/opencode/cf.log`). It may not survive reboot/shell cleanup. Restart with:
  ```bash
  /home/zenithra/.local/bin/cloudflared tunnel --url http://127.0.0.1:8899
  ```

## What was implemented

### 1) Anthropic subscription OAuth (Claude Pro/Max) — D-136 style
Reference used: `/tmp/opencode/nixxa-harness` (notably `brain/src/providers/anthropic/mod.rs`, `accounts/src/methods/anthropic.rs`, `DESIGN.md` D-136). That reference dir may be temporary.

**Backend / data model**
- `db/schema.sql`: added `llm_profiles.auth_mode` (`api_key` | `subscription`, default `api_key`) and new `llm_oauth_tokens` table (profile_id, provider, access/refresh tokens, expiry, account metadata).
- `db/migrations/0051_anthropic_subscription_profiles.sql`: migration for the above.
- `db/llm_oauth.go`: token get/save/delete helpers.
- `db/config.go`, `db/secrets.go`: plumbed auth mode / token handling.
- `server/llm_oauth_handler.go`: OAuth PKCE code-paste flow
  - `POST /api/llm/oauth/anthropic/start` (mode `subscription` or `console`)
  - `POST /api/llm/oauth/anthropic/finish` (accepts pasted `code#state`)
  - Uses public client `9d1c250a-e61b-44d9-88ed-5944d1962f5e`, redirect `https://platform.claude.com/oauth/code/callback`, token endpoint `https://platform.claude.com/v1/oauth/token`, console key creation `https://api.anthropic.com/api/oauth/claude_cli/create_api_key`.
- `server/server.go`: `profileConfig` builds subscription config; auto-refreshes expired Anthropic subscription tokens; `/api/llm/test` uses subscription tokens (not just API key). Caches invalidated on save.
- `server/server_mgmt.go`: `pgSaveProfile` preserves `auth_mode` (fixed a bug where saves reset it to `api_key`).
- `server/llmpool.go`, `server/intercept.go`: wiring for subscription profiles.
- `agent/provider.go`: `Config.AnthropicSubscription` + `anthropicSubscriptionTransport` that rewrites Anthropic requests to subscription shape:
  - `Authorization: Bearer <access_token>` (no `x-api-key`)
  - drops `x-api-key`
  - sets `anthropic-beta: claude-code-20250219,oauth-2025-04-20,interleaved-thinking-2025-05-14`
  - sets `User-Agent: claude-cli/2.1.325 (external, cli)`, `x-app: cli`, `anthropic-version: 2023-06-01`
  - ensures `?beta=true`
  - injects Claude Code identity as first system block: "You are Claude Code, Anthropic's official CLI for Claude." (keeps user system blocks after)
  - lazy refresh when token is near expiry.

**Frontend**
- `web/src/app/(main)/system/llm/page.tsx`: "Sign in with Claude" (subscription/console) flow in LLM profile UI.
- `web/src/lib/api.ts`: `startAnthropicOAuth`, `finishAnthropicOAuth`.
- `web/src/lib/types.ts`: `auth_mode` on `LLMProfile`.

**Verified (at the time)**
- DB profile exists: `Claude Subscription` (`id=3` may vary; last seen `id=3` name/model as configured, format `anthropic`, `auth_mode=subscription`, model `claude-opus-4-8`) with stored OAuth tokens.
- `/api/llm/test` for the subscription profile returned `ok:true` / reply `OK`.

**Known issue / important caveat (unresolved)**
- User reported ARTEX chat (`/chat/?c=1`) can fail with Anthropic 400: `"Third-party apps now draw from extra usage, not plan limits..."` (request_id example `req_011CiU76dr1u3uXf1ZTQbpYd`). `/api/llm/test` succeeded, so auth/transport is working; the error is Anthropic billing/policy gating for third-party subscription OAuth usage (not a malformed request). Nixxa-harness may not hit it for smaller requests or due to account/extra-usage state.
- Practical options: enable **Extra usage** for the Anthropic account, or use the **Console (create API key)** sign-in option (creates a normal API key billed to API credits, no extra-usage gate). Reducing prompt/tool size is not a reliable fix.
- Temporary debug logs added during diagnosis (`[artex-sub]`, `[profileConfig]`) were **removed** and the image rebuilt.

### 2) OpenCode Go (opencode.ai) model selection
- `web/src/app/(main)/system/llm/page.tsx`:
  - Added Format option **"OpenCode Go (opencode.ai)"** (selects OpenAI-compatible format + auto-fills base URL `https://opencode.ai/inference/go/openai/v1`).
  - When an OpenCode Go API key is pasted (or on blur), ARTEX **auto-fetches models** and opens the picker (no manual "Load models" required; manual button still works).
  - Fixed dropdown selection state so the OpenCode Go preset stays selected.
- `server/server_mgmt.go` (`/api/llm/models`): model list parsing now reads `type` and `go.training`; filters out OpenCode `decision`/`embedding` models and models with `go.training == true` (matches nixxa-harness behavior). Keeps existing limit parsing.
- Existing ARTEX policy already handles OpenCode session routing (`x-opencode-session`) for `opencode.ai` inference endpoints (`llmpolicy/policy.go` / provider transport), so no extra header work was needed.

**How to use**
1. System → LLM → create/edit profile.
2. Format: **OpenCode Go (opencode.ai)** (base URL auto-filled to `https://opencode.ai/inference/go/openai/v1`).
3. Paste OpenCode **Go** API key from https://opencode.ai/console/go.
4. Wait for model list to auto-load (or click "Load models"), pick a model, Test, Save/Activate.

**Notes**
- Use a **Go** key (`opencode.ai/console/go`). Pay-as-you-go OpenCode keys use a different endpoint and will not work here.
- ARTEX model-list endpoint returns only status on provider errors (no provider body) by design (`API returned 401 ...` means the key/route was rejected).

### 3) OpenCode Go follow-up fixes (2026-12-28, later session)
- **401 on model load was the key, not ARTEX**: OpenCode answered `401 Invalid credential` to the first key on every route (Go and Zen), straight from curl. A freshly created Go key worked. `/api/llm/models` now probes the other plan's route on a 401 from opencode.ai and says whether the key belongs to the other plan or is unknown on both (`opencodeSiblingModelsURL` in `server/server_mgmt.go`, test in `server/llm_models_opencode_test.go`).
- **Training models are listed again**: `iceman-contributor-free` and `beam-contributor` have `go.training: true` and were filtered out. They are now returned with `limits[model].training = true`, and the picker labels them "trains on your requests". Decision/embedding models stay hidden. User explicitly wants to use these two.
- **`400 MissingSessionID` on real runs**: the profile was saved with `session_header_mode=off`, so no `x-opencode-session` was sent. `llmpolicy.Resolve` now sends the header for platforms in `mandatorySessionHeader` (opencode) even when the mode is off, and the UI preset sets the mode to `auto`. Verified: `/api/llm/test` on profile 4 (`opencode`, `beam-contributor`, mode still off in DB) returns `ok:true` with `session_header: x-opencode-session`.
- **Leftovers from the subscription work fixed**: `Config.Digest()` in `agent/provider.go` had 27 verbs for 26 args (vet failure, so `go test ./agent/` did not build); `server/llm_affinity_test.go` compared `Config` with `!=` although it now holds a func (uses `reflect.DeepEqual`).
- Tests run in Docker: `go test ./agent/ ./llmpolicy/` pass; `./server/` only the LLM/affinity/policy subsets were run, not the full suite.
- Both OpenCode keys were pasted into a chat transcript; the working one should be regenerated.

## Files changed / added (uncommitted)
Modified:
- `llmpolicy/policy.go`, `llmpolicy/policy_test.go`
- `server/llm_affinity_test.go`
- `agent/provider.go`
- `db/config.go`
- `db/schema.sql`
- `db/secrets.go`
- `server/intercept.go`
- `server/llmpool.go`
- `server/server.go`
- `server/server_mgmt.go`
- `web/src/app/(main)/system/llm/page.tsx`
- `web/src/lib/api.ts`
- `web/src/lib/types.ts`

Added:
- `db/llm_oauth.go`
- `db/migrations/0051_anthropic_subscription_profiles.sql`
- `server/llm_oauth_handler.go`
- `docker-compose.override.yml` (local port remap; untracked/local convenience)
- `server/llm_models_opencode_test.go`
- `HANDOFF.md` (this file)

## Build / run commands
```bash
cd /home/zenithra/ARTEX

# start
docker compose up -d

# rebuild app image after code changes (frontend is built inside Docker image)
docker compose build artex && docker compose up -d

# status / health
docker compose ps
curl -sS http://127.0.0.1:8899/api/health

# stop (keeps volumes/data)
docker compose down
```

## Suggested next checks
- Confirm OpenCode Go key loads the model picker in the UI and a selected model passes **Test connection** / real chat.
- Decide Anthropic path for subscription profiles: enable Anthropic Extra usage, or switch profile to **Console (create API key)** sign-in.
- Consider removing `docker-compose.override.yml` from commits (local port workaround) and avoid committing secrets.
- Rotate the `ARTEX` admin password (it was set to a known test value during debugging).
- Run project tests/build checks as appropriate before committing (`go` toolchain not installed on host; builds were validated via Docker / `docker run golang:1.26.12-bookworm ...`).
