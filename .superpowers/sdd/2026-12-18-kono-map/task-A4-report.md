# Task A4 report
Built kakaoLimit.go (kakaoAllowed: pipelined INCR on per-IP/min and per-day KST keys, EXPIRE on first hit, fail-closed on Redis error with log.Printf; clientIP: CF-Connecting-IP else c.ClientIP()). KonoDetail now takes rdb and skips lookup when not allowed (200, phone/placeUrl null). router.go passes rdb. kono_test.go helper konoDetail now creates a test Redis; konoDetailWith takes an explicit rdb.
Tests: TestKakaoAllowedPerIP/PerDay/RedisDown, TestKonoDetailRateLimited (day key pre-set to 30000, lookup 0 calls). Full `go test -p 1 ./... -count=1` and `go vet ./...` PASS, Redis tests ran (not skipped).
TDD: tests written alongside; RED was a compile failure (undefined kakaoAllowed/konoDetailWith) rather than a captured run of failing assertions.
Concerns: counters increment even when the limit is already exceeded (fine); EXPIRE is a separate call after the pipeline, so a crash in between leaves a TTL-less key (commented). Kakao "day" counter is incremented even if the IP limit denies the call (denied requests still burn the daily budget slightly) — accepted for simplicity.

## Fix round 1
kakaoAllowed now INCRs the IP key first and returns false without touching the day key when over limit. INCR+EXPIRE go through a TxPipeline on every call (kakaoCount), dropping the ==1 branches and wrong comment. clientIP validates CF-Connecting-IP with net.ParseIP, else c.ClientIP().
New tests: TestKakaoAllowedSetsTTL, TestKakaoIPDenialKeepsDayCount, TestClientIP.
Command: `go test -p 1 ./internal/handler -run 'Kakao|Kono' -count=1 -v` -> all PASS (ok SingSong-Server/internal/handler); TestClientIP PASS; `go vet ./...` clean.
