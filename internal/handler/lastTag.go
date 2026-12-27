package handler

import (
	"context"
	"errors"
	"log"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
)

func lastTagKey(memberID int64) string { return "last_tag:" + strconv.FormatInt(memberID, 10) }

// saveLastTag remembers the genre list a member opened last, so the home can go on from it.
// Losing it only costs the home its genre songs, so a Redis error never fails the request.
func saveLastTag(ctx context.Context, rdb *redis.Client, memberID int64, tag string) {
	if rdb == nil || memberID <= 0 {
		return
	}
	if err := rdb.Set(ctx, lastTagKey(memberID), tag, 30*24*time.Hour).Err(); err != nil {
		log.Printf("last tag save failed: %v", err)
	}
}

// lastTag returns "" when there is none or Redis is down.
func lastTag(ctx context.Context, rdb *redis.Client, memberID int64) string {
	if rdb == nil || memberID <= 0 {
		return ""
	}
	tag, err := rdb.Get(ctx, lastTagKey(memberID)).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		log.Printf("last tag read failed: %v", err)
	}
	return tag
}
