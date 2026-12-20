package handler

import (
	"SingSong-Server/internal/pkg"
	"context"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var aiNow = time.Date(2026, 12, 20, 3, 0, 0, 0, time.UTC) // 12:00 KST

func TestAiQuotaFreeThenLimited(t *testing.T) {
	rdb, ctx := pkg.NewTestRedis(t), context.Background()
	for i := 1; i <= 5; i++ {
		q, ok := aiQuotaUse(ctx, rdb, 1, aiNow, 5)
		require.True(t, ok)
		assert.True(t, q.Allowed, "call %d", i)
		assert.Equal(t, 5-i, q.Remaining)
	}
	q, ok := aiQuotaUse(ctx, rdb, 1, aiNow, 5)
	require.True(t, ok)
	assert.False(t, q.Allowed)
	assert.Equal(t, 0, q.Remaining)
	assert.True(t, q.CanWatchAd)
}

func TestAiBonusAddsThree(t *testing.T) {
	rdb, ctx := pkg.NewTestRedis(t), context.Background()
	for i := 0; i < 5; i++ {
		_, ok := aiQuotaUse(ctx, rdb, 1, aiNow, 5)
		require.True(t, ok)
	}
	granted, remaining, ok := aiBonusGrant(ctx, rdb, 1, aiNow, 5)
	require.True(t, ok)
	assert.True(t, granted)
	assert.Equal(t, 3, remaining)
	for i := 0; i < 3; i++ {
		q, ok := aiQuotaUse(ctx, rdb, 1, aiNow, 5)
		require.True(t, ok)
		assert.True(t, q.Allowed, "bonus call %d", i+1)
	}
	q, ok := aiQuotaUse(ctx, rdb, 1, aiNow, 5)
	require.True(t, ok)
	assert.False(t, q.Allowed)
}

func TestAiBonusMaxThreePerDay(t *testing.T) {
	rdb, ctx := pkg.NewTestRedis(t), context.Background()
	for i := 0; i < aiMaxAdsPerDay; i++ {
		granted, _, ok := aiBonusGrant(ctx, rdb, 1, aiNow, 5)
		require.True(t, ok)
		assert.True(t, granted, "grant %d", i+1)
	}
	granted, _, ok := aiBonusGrant(ctx, rdb, 1, aiNow, 5)
	require.True(t, ok)
	assert.False(t, granted)
	q, ok := aiQuotaUse(ctx, rdb, 1, aiNow, 5)
	require.True(t, ok)
	assert.False(t, q.CanWatchAd)
}

func TestAiQuotaResetsAtKSTMidnight(t *testing.T) {
	rdb, ctx := pkg.NewTestRedis(t), context.Background()
	before := time.Date(2026, 12, 20, 14, 59, 0, 0, time.UTC) // 23:59 KST
	for i := 0; i < 5; i++ {
		_, ok := aiQuotaUse(ctx, rdb, 1, before, 5)
		require.True(t, ok)
	}
	q, ok := aiQuotaUse(ctx, rdb, 1, before, 5)
	require.True(t, ok)
	require.False(t, q.Allowed)
	q, ok = aiQuotaUse(ctx, rdb, 1, before.Add(time.Minute), 5)
	require.True(t, ok)
	assert.True(t, q.Allowed)
	assert.Equal(t, 4, q.Remaining)
}

func TestAiQuotaRedisDownAllows(t *testing.T) {
	rdb := redis.NewClient(&redis.Options{Addr: "localhost:1"})
	defer rdb.Close()
	_, ok := aiQuotaUse(context.Background(), rdb, 1, aiNow, 5)
	assert.False(t, ok)
}

func TestAiDailyFree(t *testing.T) {
	for in, want := range map[string]int{"": 0, "5": 5, "x": 0, "-1": 0} {
		t.Setenv("AI_DAILY_FREE", in)
		assert.Equal(t, want, aiDailyFree(), in)
	}
}

func TestAiQuotaSetsTTL(t *testing.T) {
	rdb, ctx := pkg.NewTestRedis(t), context.Background()
	_, ok := aiQuotaUse(ctx, rdb, 1, aiNow, 5)
	require.True(t, ok)
	_, _, ok = aiBonusGrant(ctx, rdb, 1, aiNow, 5)
	require.True(t, ok)
	assert.Greater(t, rdb.TTL(ctx, "airec:quota:1:20261220").Val(), time.Duration(0))
	assert.Greater(t, rdb.TTL(ctx, "airec:bonus:1:20261220").Val(), time.Duration(0))
}

func TestAiQuotaDeniedDoesNotConsume(t *testing.T) {
	rdb, ctx := pkg.NewTestRedis(t), context.Background()
	for i := 0; i < 5; i++ {
		_, ok := aiQuotaUse(ctx, rdb, 1, aiNow, 5)
		require.True(t, ok)
	}
	q, ok := aiQuotaUse(ctx, rdb, 1, aiNow, 5)
	require.True(t, ok)
	require.False(t, q.Allowed)
	granted, remaining, ok := aiBonusGrant(ctx, rdb, 1, aiNow, 5)
	require.True(t, ok)
	assert.True(t, granted)
	assert.Equal(t, 3, remaining)
	for i := 0; i < 3; i++ {
		q, ok := aiQuotaUse(ctx, rdb, 1, aiNow, 5)
		require.True(t, ok)
		assert.True(t, q.Allowed, "bonus call %d", i+1)
	}
	q, ok = aiQuotaUse(ctx, rdb, 1, aiNow, 5)
	require.True(t, ok)
	assert.False(t, q.Allowed)
}
