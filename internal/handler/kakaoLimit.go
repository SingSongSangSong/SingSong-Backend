package handler

import (
	"context"
	"log"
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
func kakaoAllowed(ctx context.Context, rdb *redis.Client, ip string, now time.Time) bool {
	now = now.In(konoKST)
	ipKey := "kono:kakao:ip:" + ip + ":" + now.Format("200601021504")
	dayKey := "kono:kakao:day:" + now.Format("20060102")
	pipe := rdb.Pipeline()
	ipN, dayN := pipe.Incr(ctx, ipKey), pipe.Incr(ctx, dayKey)
	if _, err := pipe.Exec(ctx); err != nil {
		log.Printf("kakao limit redis: %v", err)
		return false
	}
	// TTL only when the counter is new; a crash between INCR and EXPIRE leaves a key until the next first-hit.
	if ipN.Val() == 1 {
		rdb.Expire(ctx, ipKey, 2*time.Minute)
	}
	if dayN.Val() == 1 {
		rdb.Expire(ctx, dayKey, 48*time.Hour)
	}
	return ipN.Val() <= kakaoPerIPPerMinute && dayN.Val() <= kakaoPerDay
}

func clientIP(c *gin.Context) string {
	if ip := c.GetHeader("CF-Connecting-IP"); ip != "" {
		return ip
	}
	return c.ClientIP()
}
