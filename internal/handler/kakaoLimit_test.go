package handler

import (
	"SingSong-Server/internal/pkg"
	"context"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKakaoAllowedPerIP(t *testing.T) {
	rdb, ctx := pkg.NewTestRedis(t), context.Background()
	now := time.Date(2026, 12, 18, 10, 0, 5, 0, time.UTC)
	for i := 1; i <= kakaoPerIPPerMinute; i++ {
		require.True(t, kakaoAllowed(ctx, rdb, "1.1.1.1", now), "call %d", i)
	}
	assert.False(t, kakaoAllowed(ctx, rdb, "1.1.1.1", now))
	assert.True(t, kakaoAllowed(ctx, rdb, "2.2.2.2", now), "other IP")
	assert.True(t, kakaoAllowed(ctx, rdb, "1.1.1.1", now.Add(time.Minute)), "next minute")
}

func TestKakaoAllowedPerDay(t *testing.T) {
	rdb, ctx := pkg.NewTestRedis(t), context.Background()
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC) // 19:00 KST, 12-18
	require.NoError(t, rdb.Set(ctx, "kono:kakao:day:20261218", kakaoPerDay, 0).Err())
	assert.False(t, kakaoAllowed(ctx, rdb, "1.1.1.1", now))
}

func TestKakaoAllowedRedisDown(t *testing.T) {
	rdb := redis.NewClient(&redis.Options{Addr: "localhost:1"})
	defer rdb.Close()
	assert.False(t, kakaoAllowed(context.Background(), rdb, "1.1.1.1", time.Now()))
}

func TestKonoDetailRateLimited(t *testing.T) {
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	k := addKono(t, db, "k", 37.5, 127.5, true, false)
	require.NoError(t, rdb.Set(context.Background(), "kono:kakao:day:"+time.Now().In(konoKST).Format("20060102"), kakaoPerDay, 0).Err())
	calls := 0
	lookup := fakeLookup("02-1", "http://p", nil)
	code, d := konoDetailWith(t, db, rdb, strconv.FormatInt(k, 10), func(ctx context.Context, n string, a, b float64) (string, string, error) {
		calls++
		return lookup(ctx, n, a, b)
	})
	require.Equal(t, http.StatusOK, code)
	assert.Zero(t, calls)
	assert.Nil(t, d["phone"])
	assert.Nil(t, d["placeUrl"])
}

func TestKakaoAllowedSetsTTL(t *testing.T) {
	rdb, ctx := pkg.NewTestRedis(t), context.Background()
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC) // 19:00 KST
	require.True(t, kakaoAllowed(ctx, rdb, "1.1.1.1", now))
	assert.Greater(t, rdb.TTL(ctx, "kono:kakao:ip:1.1.1.1:202612181900").Val(), time.Duration(0))
	assert.Greater(t, rdb.TTL(ctx, "kono:kakao:day:20261218").Val(), time.Duration(0))
}

func TestKakaoIPDenialKeepsDayCount(t *testing.T) {
	rdb, ctx := pkg.NewTestRedis(t), context.Background()
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	for i := 0; i < kakaoPerIPPerMinute+5; i++ {
		kakaoAllowed(ctx, rdb, "1.1.1.1", now)
	}
	assert.Equal(t, strconv.Itoa(kakaoPerIPPerMinute), rdb.Get(ctx, "kono:kakao:day:20261218").Val())
}

func TestClientIP(t *testing.T) {
	for header, want := range map[string]string{"203.0.113.9": "203.0.113.9", "not-an-ip": "192.0.2.1", "": "192.0.2.1"} {
		c, _ := pkg.NewTestGinContext("GET", "/", "")
		c.Request.RemoteAddr = "192.0.2.1:1234"
		if header != "" {
			c.Request.Header.Set("CF-Connecting-IP", header)
		}
		assert.Equal(t, want, clientIP(c), header)
	}
}
