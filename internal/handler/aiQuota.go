package handler

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// shortcut: 보상은 클라이언트를 믿음, 보너스 남용이 보이면 AdMob SSV로
const (
	aiBonusPerAd    = 3
	aiMaxAdsPerDay  = 3
	aiCounterExpiry = 48 * time.Hour
)

type aiQuota struct {
	Allowed    bool
	Remaining  int
	CanWatchAd bool
}

func aiDailyFree() int {
	n, err := strconv.Atoi(os.Getenv("AI_DAILY_FREE"))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// aiFlag reads a rollout switch: empty (off), or comma-separated member ids and "all" ("all,187"). listed means the member
// is named one by one, i.e. a tester.
func aiFlag(env string, memberID int64) (on, listed bool) {
	for _, id := range strings.Split(os.Getenv(env), ",") {
		switch id = strings.TrimSpace(id); {
		case memberID > 0 && id == strconv.FormatInt(memberID, 10):
			return true, true
		case id == "all":
			on = true
		}
	}
	return on, false
}

func aiKeys(memberID int64, now time.Time) (quotaKey, bonusKey string) {
	day := now.In(konoKST).Format("20060102")
	return fmt.Sprintf("airec:quota:%d:%s", memberID, day), fmt.Sprintf("airec:bonus:%d:%s", memberID, day)
}

// aiGetInt reads a counter; a missing key is 0.
func aiGetInt(ctx context.Context, rdb *redis.Client, key string) (int, error) {
	n, err := rdb.Get(ctx, key).Int()
	if err == redis.Nil {
		return 0, nil
	}
	return n, err
}

// aiQuotaUse counts one AI recommendation. ok=false means Redis failed; the caller should allow and alert.
func aiQuotaUse(ctx context.Context, rdb *redis.Client, memberID int64, now time.Time, free int) (q aiQuota, ok bool) {
	quotaKey, bonusKey := aiKeys(memberID, now)
	used, ok := kakaoCount(ctx, rdb, quotaKey, aiCounterExpiry)
	if !ok {
		return q, false
	}
	ads, err := aiGetInt(ctx, rdb, bonusKey)
	if err != nil {
		return q, false
	}
	limit := free + min(ads, aiMaxAdsPerDay)*aiBonusPerAd
	allowed := int(used) <= limit
	if !allowed {
		// denied calls must not eat the ad bonus
		if err := rdb.Decr(ctx, quotaKey).Err(); err != nil {
			return q, false
		}
		used--
	}
	return aiQuota{Allowed: allowed, Remaining: max(limit-int(used), 0), CanWatchAd: ads < aiMaxAdsPerDay}, true
}

// aiBonusGrant records one rewarded ad. Over-limit INCRs are not rolled back; the cap uses min().
func aiBonusGrant(ctx context.Context, rdb *redis.Client, memberID int64, now time.Time, free int) (granted bool, remaining int, ok bool) {
	quotaKey, bonusKey := aiKeys(memberID, now)
	ads, ok := kakaoCount(ctx, rdb, bonusKey, aiCounterExpiry)
	if !ok {
		return false, 0, false
	}
	used, err := aiGetInt(ctx, rdb, quotaKey)
	if err != nil {
		return false, 0, false
	}
	limit := free + min(int(ads), aiMaxAdsPerDay)*aiBonusPerAd
	return int(ads) <= aiMaxAdsPerDay, max(limit-used, 0), true
}
