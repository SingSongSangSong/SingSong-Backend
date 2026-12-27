package handler

import (
	"SingSong-Server/internal/airec"
	"SingSong-Server/internal/pkg"
	"context"
	"database/sql"
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/volatiletech/null/v8"
)

type AiSongResponse struct {
	FunctionCallingDetailResponse
	Reasons []string `json:"reasons"`
}

type FunctionCallingWithTypesResponse struct {
	Songs   []AiSongResponse `json:"songs"`
	Message string           `json:"message"`
	// 한도가 켜졌을 때만 채워짐
	Limited    bool `json:"limited,omitempty"`
	CanWatchAd bool `json:"canWatchAd,omitempty"`
	Remaining  *int `json:"remaining,omitempty"`
	// 이 답의 기록 번호: 앱이 👍/👎를 보낼 때 쓴다. 기록에 실패하면 없다
	LogID *int64 `json:"logId,omitempty"`
}

// FunctionCallingWithTypesRecommedation godoc
// @Summary      LLM으로 검색하기
// @Description  LLM의 사용자 입력을 토대로 추천된 노래를 반환합니다. 20개의 노래를 반환합니다
// @Tags         Recommendation
// @Accept       json
// @Produce      json
// @Param        input   body      LlmRequest  true  "인풋"
// @Success      200 {object} pkg.BaseResponseStruct{data=FunctionCallingWithTypesResponse} "성공"
// @Router       /v2/recommend/recommendation/functionCallingWithTypes [post]
// @Security BearerAuth
func FunctionCallingWithTypesRecommedation(db *sql.DB, rdb *redis.Client, deps airec.Deps) gin.HandlerFunc {
	return func(c *gin.Context) {
		// Get memberId from the middleware (assumed that the middleware sets the memberId)
		memberId, exists := c.Get("memberId")
		if !exists {
			pkg.SendToSentryWithStack(c, fmt.Errorf("memberId not found in context"))
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - memberId not found", nil)
			return
		}

		//성별 조회
		gender, ok := c.Get("gender")
		if !ok {
			pkg.SendToSentryWithStack(c, fmt.Errorf("gender not found in context"))
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - gender not found", nil)
			return
		}

		//
		birthYear, ok := c.Get("birthYear")
		if !ok {
			pkg.SendToSentryWithStack(c, fmt.Errorf("birthyear not found in context"))
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - birthyear not found", nil)
			return
		}

		// Get the input from the request body
		llmRequest := LlmRequest{}
		if err := c.ShouldBindJSON(&llmRequest); err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - "+err.Error(), nil)
			return
		}

		// Ensure memberId is cast to int64
		if _, ok := memberId.(int64); !ok {
			pkg.SendToSentryWithStack(c, fmt.Errorf("memberId found in context is invalid type"))
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - invalid memberId type", nil)
			return
		}

		text := airec.Normalize(llmRequest.UserInput)
		if text == "" {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - userInput is empty", nil)
			return
		}

		planned, tester := aiFlag("AI_PLAN", memberId.(int64))
		var remaining *int
		if free := aiDailyFree(); free > 0 && rdb != nil && !tester {
			q, ok := aiQuotaUse(c.Request.Context(), rdb, memberId.(int64), time.Now(), free)
			if !ok {
				log.Printf("ai quota redis error")                               // never log the text
				pkg.SendToSentryWithStack(c, fmt.Errorf("ai quota redis error")) // fail open
			} else if !q.Allowed {
				pkg.BaseResponse(c, http.StatusOK, "success", FunctionCallingWithTypesResponse{
					Songs: []AiSongResponse{}, Message: fmt.Sprintf("오늘 AI 추천 %d번을 다 썼어요", free),
					Limited: true, CanWatchAd: q.CanWatchAd,
				})
				return
			} else {
				remaining = &q.Remaining
			}
		}

		g, _ := gender.(string)
		by, _ := birthYear.(string)
		year, _ := strconv.Atoi(by) // 0 = unknown
		start := time.Now()
		d := deps
		d.Rand = rand.New(rand.NewSource(start.UnixNano())) // *rand.Rand is not goroutine-safe
		lang := appLang(llmRequest.Lang)
		user := airec.User{MemberID: memberId.(int64), Gender: g, BirthYear: year, Foreign: lang != ""}
		var res airec.Result
		var err error
		if planned {
			share, _ := aiFlag("AI_PLAN_SHARE", user.MemberID)
			res, err = airec.Ask(c.Request.Context(), d, user, text, lang, share)
		} else {
			res, err = airec.Recommend(c.Request.Context(), d, user, text)
		}
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}
		log.Printf("airec path=%s cands=%d songs=%d took=%s", res.Path, res.Candidates, len(res.Songs), time.Since(start))

		ids := make([]int64, len(res.Songs))
		for i, s := range res.Songs {
			ids[i] = s.SongInfoID
		}
		var plan any // SQL null on the old path
		if res.Plan != nil {
			plan = string(res.Plan)
		}
		var logID *int64
		// 1s: the answer is ready and the app gives up at 10s; a stuck log must not cost the member the answer
		lctx, cancel := context.WithTimeout(c.Request.Context(), time.Second)
		var id int64
		if err := db.QueryRowContext(lctx, `insert into llm_search_log (member_id, search_text, path, song_ids, plan) values ($1, $2, $3, $4, $5)
			returning llm_search_log_id`, memberId.(int64), text, res.Path, ids, plan).Scan(&id); err != nil {
			log.Printf("llm_search_log insert failed: %v", err) // never log the text; the answer still goes out
			if c.Request.Context().Err() == nil {               // a member who hung up is not our failure
				pkg.SendToSentryWithStack(c, fmt.Errorf("llm_search_log insert failed: %w", err))
			}
		} else {
			logID = &id
		}
		cancel()

		songs, err := fillAiSongs(c.Request.Context(), db, memberId.(int64), res.Songs)
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", FunctionCallingWithTypesResponse{Songs: songs, Message: res.Message, Remaining: remaining, LogID: logID})
	}
}

// fillAiSongs adds album, links, keep and comment info to the ranked songs, keeping their order.
func fillAiSongs(ctx context.Context, db *sql.DB, memberId int64, ranked []airec.Scored) ([]AiSongResponse, error) {
	out := make([]AiSongResponse, 0, len(ranked))
	if len(ranked) == 0 {
		return out, nil
	}
	ids := make([]int64, len(ranked))
	for i, s := range ranked {
		ids[i] = s.SongInfoID
	}
	rows, err := db.QueryContext(ctx, `
		SELECT si.song_info_id, si.song_number, si.song_name, si.artist_name, si.album, si.is_mr, si.is_live,
			si.melon_song_id, si.lyrics_video_link, si.tj_youtube_link,
			(SELECT COUNT(*) FROM comment c WHERE c.song_info_id = si.song_info_id AND c.deleted_at IS NULL),
			(SELECT COUNT(*) FROM keep_song ks WHERE ks.song_info_id = si.song_info_id AND ks.deleted_at IS NULL),
			EXISTS (
				SELECT 1 FROM keep_song WHERE song_info_id = si.song_info_id AND deleted_at IS NULL AND keep_list_id IN (
					SELECT keep_list_id FROM keep_list WHERE member_id = $2 AND deleted_at IS NULL
				)
			)
		FROM song_info si WHERE si.song_info_id = ANY($1)`, ids, memberId)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byID := make(map[int64]FunctionCallingDetailResponse, len(ids))
	for rows.Next() {
		var d FunctionCallingDetailResponse
		var album, melonSongId, lyricsLink, tjLink null.String
		var isMr, isLive null.Bool
		if err := rows.Scan(&d.SongInfoId, &d.SongNumber, &d.SongName, &d.SingerName, &album, &isMr, &isLive,
			&melonSongId, &lyricsLink, &tjLink, &d.CommentCount, &d.KeepCount, &d.IsKeep); err != nil {
			return nil, err
		}
		d.Album, d.IsMr, d.IsLive = album.String, isMr.Bool, isLive.Bool
		d.MelonLink = CreateMelonLinkByMelonSongId(melonSongId)
		d.LyricsYoutubeLink, d.TJYoutubeLink = lyricsLink.String, tjLink.String
		d.LyricsVideoID, d.TJVideoID = ExtractVideoID(lyricsLink.String), TJVideoID(tjLink.String)
		byID[d.SongInfoId] = d
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, s := range ranked {
		if d, ok := byID[s.SongInfoID]; ok {
			reasons := s.Reasons
			if reasons == nil {
				reasons = []string{}
			}
			out = append(out, AiSongResponse{FunctionCallingDetailResponse: d, Reasons: reasons})
		}
	}
	return out, nil
}
