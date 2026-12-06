package handler

import (
	"SingSong-Server/conf"
	"encoding/json"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"log"
	"strconv"
	"time"
)

// SongResponse songHomeResponse songResponse가 동일한 것으로 가정하고 사용
type SongResponse struct {
	SongNumber   int    `json:"songNumber"`
	SongName     string `json:"songName"`
	SingerName   string `json:"singerName"`
	SongInfoId   int64  `json:"songId"`
	Album        string `json:"album"`
	IsMr         bool   `json:"isMr"`
	IsLive       bool   `json:"isLive"`
	IsKeep       bool   `json:"isKeep"`
	KeepCount    int    `json:"keepCount"`
	CommentCount int    `json:"commentCount"`
	MelonLink    string `json:"melonLink"`
}

type UserProfileResponse struct {
	Songs []SongResponse `json:"songs"`
}

var (
	GrpcAddr = conf.GrpcConfigInstance.Addr
)

const aiPreparingMessage = "AI 추천은 준비 중이에요"

// aiServerDisabled: GRPC_ADDR이 비어 있으면 AI 서버를 쓰지 않는 배포다.
func aiServerDisabled() bool { return GrpcAddr == "" }

func getRefreshHistoryForMilvus(c *gin.Context, redisClient *redis.Client, memberId int64) []int64 {
	key := generateRefreshKeyForMilvus(memberId)

	val, err := redisClient.Get(c, key).Result()
	if err == redis.Nil {
		return []int64{}
	} else if err != nil {
		log.Printf("Failed to get history from Redis: %v", err)
		return []int64{}
	}

	var history []int64
	err = json.Unmarshal([]byte(val), &history)
	if err != nil {
		log.Printf("Failed to unmarshal history: %v", err)
		return []int64{}
	}

	return history
}

func generateRefreshKeyForMilvus(memberId int64) string {
	return "aiRecommendation:" + strconv.FormatInt(memberId, 10) + ":" + "milvus"
}

func setRefreshHistoryForMilvus(c *gin.Context, redisClient *redis.Client, memberId int64, history []int64) {
	key := generateRefreshKeyForMilvus(memberId)

	historyJSON, err := json.Marshal(history)
	if err != nil {
		log.Printf("Failed to marshal history: %v", err)
		return
	}

	redisClient.Set(c, key, historyJSON, 30*time.Minute)
}
