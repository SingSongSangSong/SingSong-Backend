package handler

import (
	"context"
	"log"
	"net"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

// Kakao local API budget guard. Only counters live in Redis; Kakao results are never cached.
const (
	kakaoPerIPPerMinute = 30
	kakaoPerDay         = 30000
)

var konoKST = time.FixedZone("KST", 9*3600)

// kakaoAllowed counts one live Kakao lookup. Fails closed: a Redis error means no Kakao call.
// The per-IP key is checked first so a flooding IP cannot drain the global daily budget.
func kakaoAllowed(ctx context.Context, rdb *redis.Client, ip string, now time.Time) bool {
	now = now.In(konoKST)
	ipN, ok := kakaoCount(ctx, rdb, "kono:kakao:ip:"+ip+":"+now.Format("200601021504"), 2*time.Minute)
	if !ok || ipN > kakaoPerIPPerMinute {
		return false
	}
	dayN, ok := kakaoCount(ctx, rdb, "kono:kakao:day:"+now.Format("20060102"), 48*time.Hour)
	return ok && dayN <= kakaoPerDay
}

// kakaoCount INCRs key and refreshes its TTL atomically (the window is in the key name, so refreshing is harmless).
func kakaoCount(ctx context.Context, rdb *redis.Client, key string, ttl time.Duration) (int64, bool) {
	pipe := rdb.TxPipeline()
	n := pipe.Incr(ctx, key)
	pipe.Expire(ctx, key, ttl)
	if _, err := pipe.Exec(ctx); err != nil {
		log.Printf("kakao limit redis: %v", err)
		return 0, false
	}
	return n.Val(), true
}

func clientIP(c *gin.Context) string {
	if ip := c.GetHeader("CF-Connecting-IP"); net.ParseIP(ip) != nil {
		return ip
	}
	return c.ClientIP()
}
