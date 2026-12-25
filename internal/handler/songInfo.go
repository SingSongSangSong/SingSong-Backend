package handler

import (
	"SingSong-Server/internal/db/models"
	"SingSong-Server/internal/pkg"
	"database/sql"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/volatiletech/null/v8"
	"github.com/volatiletech/sqlboiler/v4/queries/qm"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// descSince: summaries rewritten from 2026-12-07 on (song-desc update SQL sets tagged_at). Older ones were never checked, so they stay hidden.
var descSince = time.Date(2026, 12, 7, 0, 0, 0, 0, time.FixedZone("KST", 9*3600))

func songDescription(s *models.SongInfo) string {
	if !s.TaggedAt.Valid || s.TaggedAt.Time.Before(descSince) {
		return ""
	}
	return s.LyricsSummary.String
}

type songInfoResponse struct {
	SongNumber        int      `json:"songNumber"`
	SongName          string   `json:"songName"`
	SingerName        string   `json:"singerName"`
	Tags              []string `json:"tags"`
	SongInfoId        int64    `json:"songId"`
	Album             string   `json:"album"`
	Octave            string   `json:"octave"`
	Description       string   `json:"description"`
	IsKeep            bool     `json:"isKeep"`
	KeepCount         int64    `json:"keepCount"`
	CommentCount      int64    `json:"commentCount"`
	IsMr              bool     `json:"isMr"`
	IsLive            bool     `json:"isLive"`
	MelonLink         string   `json:"melonLink"`
	LyricsYoutubeLink string   `json:"lyricsYoutubeLink"`
	TJYoutubeLink     string   `json:"tjYoutubeLink"`
	LyricsVideoID     string   `json:"lyricsVideoId"`
	TJVideoID         string   `json:"tjVideoId"`
	IsSungToday       bool     `json:"isSungToday"`
	IsUnknown         bool     `json:"isUnknown"`
	MyKey             *int     `json:"myKey"` // 0 = 원키, null = 안 적음
}

// GetSongInfo godoc
// @Summary      노래 상세 정보를 조회합니다
// @Description  노래 상세 정보를 조회합니다
// @Tags         Songs
// @Accept       json
// @Produce      json
// @Param        songId path string true "songId"
// @Success      200 {object} pkg.BaseResponseStruct{data=[]songInfoResponse} "성공"
// @Router       /v1/songs/{songId} [get]
// @Security BearerAuth
func GetSongInfo(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		songInfoId := c.Param("songId")
		if songInfoId == "" {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - cannot find songId in path variable", nil)
			return
		}

		memberId, exists := c.Get("memberId")
		if !exists {
			pkg.SendToSentryWithStack(c, fmt.Errorf("memberId not found in context"))
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - memberId not found", nil)
			return
		}

		//노래 정보 조회
		one, err := models.SongInfos(qm.Where("song_info_id = ?", songInfoId)).One(c.Request.Context(), db)
		if err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - no song", nil)
			return
		}

		//유저의 keep 여부 조회
		all, err := models.KeepLists(qm.Where("member_id = ? AND deleted_at IS NULL", memberId)).All(c.Request.Context(), db)
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}
		keepListIds := make([]interface{}, len(all))
		for i, keep := range all {
			keepListIds[i] = keep.KeepListID
		}
		isKeep, err := models.KeepSongs(
			qm.WhereIn("keep_list_id in ?", keepListIds...),
			qm.And("song_info_id = ?", one.SongInfoID),
			qm.And("deleted_at IS NULL"),
		).Exists(c.Request.Context(), db)
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}

		commentCount, err := models.Comments(qm.Where("song_info_id = ? AND deleted_at is null", one.SongInfoID)).Count(c.Request.Context(), db)
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}

		keepCount, err := models.KeepSongs(qm.Where("song_info_id = ? AND deleted_at is null", one.SongInfoID)).Count(c.Request.Context(), db)
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}

		sung, err := sungToday(c.Request.Context(), db, c.GetInt64("memberId"))
		if err != nil { // old app versions depend on this endpoint: report, don't fail
			pkg.SendToSentryWithStack(c, err)
		}
		isSungToday := false
		for _, id := range sung {
			isSungToday = isSungToday || id == one.SongInfoID
		}

		unknown, err := unknownSongIDs(c.Request.Context(), db, c.GetInt64("memberId"))
		if err != nil { // same as sung: report, don't fail
			pkg.SendToSentryWithStack(c, err)
		}
		isUnknown := false
		for _, id := range unknown {
			isUnknown = isUnknown || id == one.SongInfoID
		}

		key, err := myKey(c.Request.Context(), db, c.GetInt64("memberId"), one.SongInfoID)
		if err != nil { // same as sung: report, don't fail
			pkg.SendToSentryWithStack(c, err)
		}

		response := songInfoResponse{
			SongNumber:        one.SongNumber,
			SongName:          one.SongName,
			SingerName:        one.ArtistName,
			SongInfoId:        one.SongInfoID,
			Tags:              []string{}, //todo: tags
			Album:             one.Album.String,
			Octave:            one.Octave.String,
			Description:       songDescription(one),
			IsKeep:            isKeep,
			CommentCount:      commentCount,
			KeepCount:         keepCount,
			IsMr:              one.IsMR.Bool,
			IsLive:            one.IsLive.Bool,
			MelonLink:         CreateMelonLinkByMelonSongId(one.MelonSongID),
			LyricsYoutubeLink: one.LyricsVideoLink.String,
			TJYoutubeLink:     one.TJYoutubeLink.String,
			LyricsVideoID:     ExtractVideoID(one.LyricsVideoLink.String),
			TJVideoID:         TJVideoID(one.TJYoutubeLink.String),
			IsSungToday:       isSungToday,
			IsUnknown:         isUnknown,
			MyKey:             key,
		}

		// 비동기적으로 member_action 저장
		go logMemberAction(db, memberId, "CLICK", 0.5, songInfoId)

		pkg.BaseResponse(c, http.StatusOK, "ok", response)
	}
}

func CreateMelonLinkByMelonSongId(melonSongId null.String) string {
	if melonSongId.Valid && melonSongId.String != "" {
		return "https://www.melon.com/song/detail.htm?songId=" + melonSongId.String
	}
	return "https://www.melon.com/"
}

func parseTags(tagString string) []string {
	tags := make([]string, 0)
	if trimmedTags := strings.TrimSpace(tagString); trimmedTags != "" {
		for _, tag := range strings.Split(trimmedTags, ",") {
			trimmedTag := strings.TrimSpace(tag)
			if trimmedTag != "" {
				tags = append(tags, trimmedTag)
			}
		}
	}
	return tags
}

// ExtractVideoID는 유튜브 URL에서 동영상 ID를 추출합니다.
// 동영상 ID를 찾을 수 없을 경우 빈 문자열을 반환합니다.
func ExtractVideoID(inputURL string) string {
	parsedURL, err := url.Parse(inputURL)
	if err != nil {
		return ""
	}

	// 쿼리 파라미터에서 "v" 값 확인
	queryParams := parsedURL.Query()
	if videoID, found := queryParams["v"]; found && len(videoID[0]) == 11 {
		return videoID[0]
	}

	// /embed/ 또는 /v/ 경로에서 동영상 ID 추출
	pathSegments := strings.Split(parsedURL.Path, "/")
	for _, segment := range pathSegments {
		if len(segment) == 11 {
			return segment
		}
	}

	// 동영상 ID를 찾지 못한 경우 빈 문자열 반환
	return ""
}

// TJVideoID는 항상 빈 값이다: TJ(Ziller)가 우리 앱 임베드를 막아 재생 불가 화면이 뜬다.
// 빈 값이면 앱은 가사 영상만 보여주거나 '유튜브에서 찾기'로 넘어간다. 다시 열려면 ExtractVideoID(tjLink)를 돌려준다.
func TJVideoID(tjLink string) string { return "" }
