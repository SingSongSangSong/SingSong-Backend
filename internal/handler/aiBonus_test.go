package handler

import (
	"SingSong-Server/internal/pkg"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func callBonus(t *testing.T, rdb *redis.Client, id int64) map[string]any {
	c, rec := pkg.NewTestGinContext("POST", "/ai-bonus", `{}`)
	c.Set("memberId", id)
	AiBonus(rdb)(c)
	require.Equal(t, http.StatusOK, rec.Code)
	var out struct{ Data map[string]any }
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	return out.Data
}

func TestAiBonusEndpoint(t *testing.T) {
	t.Setenv("AI_DAILY_FREE", "5")
	db, rdb := pkg.NewTestPG(t), pkg.NewTestRedis(t)
	id := addTestMember(t, db)
	seedSongs(t, db, 5)
	for i := 0; i < 5; i++ {
		callAiWith(t, db, rdb, id, `{"userInput":"발라드"}`)
	}
	_, d := callAiWith(t, db, rdb, id, `{"userInput":"발라드"}`)
	require.Equal(t, true, d["limited"])
	b := callBonus(t, rdb, id)
	assert.Equal(t, true, b["granted"])
	assert.EqualValues(t, 3, b["remaining"])
	code, d := callAiWith(t, db, rdb, id, `{"userInput":"발라드"}`)
	require.Equal(t, http.StatusOK, code)
	assert.NotEmpty(t, d["songs"])
}

func TestAiBonusFourthRefused(t *testing.T) {
	t.Setenv("AI_DAILY_FREE", "5")
	rdb := pkg.NewTestRedis(t)
	for i := 0; i < 3; i++ {
		assert.Equal(t, true, callBonus(t, rdb, 1)["granted"])
	}
	assert.Equal(t, false, callBonus(t, rdb, 1)["granted"])
}

func TestAiBonusOffWhenNoLimit(t *testing.T) {
	rdb := pkg.NewTestRedis(t)
	b := callBonus(t, rdb, 1)
	assert.Equal(t, true, b["granted"])
	assert.EqualValues(t, 0, b["remaining"])
}
