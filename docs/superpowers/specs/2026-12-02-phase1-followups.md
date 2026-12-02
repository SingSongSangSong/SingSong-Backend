# Phase 1 follow-ups (from the final review)

What phase 1 (backend → PostgreSQL) left for later phases. The ledger was deleted after the review; this file is the record.

## Phase 2 deploy checklist (must do before going public)
- Set `SERVER_MODE=prod` in the deploy values. Without it, `Env` defaults to `local`, which turns on SQL debug logs and skips the empty-`SECRET_KEY` guard.
- Block admin endpoints in the HTTPRoute, or put them behind auth: `POST /api/v1/version/update`, `/api/v1/notifications/announcements`, `/api/v1/notifications/test`. They are unauthenticated today, which predates this phase.
- Create the `singsong` DB with a UTF-8 `LC_CTYPE` (e.g. `C.UTF-8`, `template0`). Check that `select show_trgm('사랑')` returns trigrams. Under a `C` ctype, Korean gets no trigrams and search ranking falls apart.
- Check the cluster's CNPG PostgreSQL version. Local runs used 16 and CI uses 17.
- Use `/health` (which pings DB and Redis) as the readiness probe only, not liveness.
- Chart: run a k8s CronJob every hour with `args: ["chart"]`. Keys have a 4800s TTL, and the job writes both the current and the next hour.
- Don't expose pprof (`:6060`) or swagger through the Service or Route.
- Image: `ghcr.io/singsongsangsong/singsong-backend:<sha7>`, distroless `:nonroot` (uid 65532), 68.8MB.

## Phase 3 (data, together with the song backfill)
- Search indexes: add `gin (replace(song_name,' ','') gin_trgm_ops)` and the same for `artist_name`. The current trigram GIN index isn't used because the query applies `replace()` and OR.
- Song-number search uses a `song_number::text` cast, which skips the btree index. Parse the keyword with Atoi and compare as an integer.
- Tag sorting doesn't yet include `popularity` (spec §4).
- v1 home/refresh map the old v1 tag names onto approximate v4 columns (`englishTagToColumn`).

## Later
- `/v1/chart` can't read the job's JSON (int vs string, and different key names). The current app only uses v2.
- Wrong IDs return 500 (pre-existing). The smoke test only asserts `<500`.
- Tests: `-p 1` is required because the packages share one DB. The `/health` 503 path, playlistStory branches and chart fill/ranking have no tests.
- CI: no test runs on PRs, and the arm64 build is slow because it compiles under QEMU (could cross-compile instead).
