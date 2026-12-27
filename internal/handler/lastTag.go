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
func saveLastTag(rdb *redis.Client, memberID int64, tag string) {
	if rdb == nil || memberID <= 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := rdb.Set(ctx, lastTagKey(memberID), tag, 30*24*time.Hour).Err(); err != nil {
		log.Printf("last tag save failed: %v", err)
	}
}

// lastTag returns "" when there is none or Redis is down. The home waits for it, so not for long.
func lastTag(ctx context.Context, rdb *redis.Client, memberID int64) string {
	if rdb == nil || memberID <= 0 {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	tag, err := rdb.Get(ctx, lastTagKey(memberID)).Result()
	if err != nil && !errors.Is(err, redis.Nil) {
		log.Printf("last tag read failed: %v", err)
	}
	return tag
}
