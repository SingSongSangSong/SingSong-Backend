package conf

import (
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPostgresDSN(t *testing.T) {
	t.Setenv("DB_HOST", "h")
	t.Setenv("DB_PORT", "5432")
	t.Setenv("DB_USER", "u")
	t.Setenv("DB_PASSWORD", "p w")
	t.Setenv("DB_NAME", "d")
	dsn := PostgresDSN()
	cfg, err := pgx.ParseConfig(dsn)
	require.NoError(t, err)
	assert.Equal(t, "h", cfg.Host)
	assert.Equal(t, "p w", cfg.Password)
	assert.Equal(t, "d", cfg.Database)
	assert.Equal(t, "Asia/Seoul", cfg.RuntimeParams["timezone"])
}

func TestRedisDB(t *testing.T) {
	assert.Equal(t, 0, RedisDB())
	t.Setenv("REDIS_DB", "3")
	assert.Equal(t, 3, RedisDB())
	t.Setenv("REDIS_DB", "x")
	assert.Equal(t, 0, RedisDB())
}
