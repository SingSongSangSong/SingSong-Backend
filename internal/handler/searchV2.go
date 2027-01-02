package handler

import (
	"SingSong-Server/internal/airec"
	"SingSong-Server/internal/db/models"
	"SingSong-Server/internal/pkg"
	"context"
	"database/sql"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/volatiletech/sqlboiler/v4/queries/qm"
	"log"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

var (
	defaultSearchSize = "20"
	defaultSearchPage = "1"
)

type SongSearchInfoV2Response struct {
	SongNumber        int    `json:"songNumber"`
	SongName          string `json:"songName"`
	SingerName        string `json:"singerName"`
	SongInfoId        int64  `json:"songId"`
	Album             string `json:"album"`
	IsMr              bool   `json:"isMr"`
	IsLive            bool   `json:"isLive"`
	MelonLink         string `json:"melonLink"`
	IsKeep            bool   `json:"isKeep"`
	LyricsYoutubeLink string `json:"lyricsYoutubeLink"`
	TJYoutubeLink     string `json:"tjYoutubeLink"`
	LyricsVideoID     string `json:"lyricsVideoId"`
	TJVideoID         string `json:"tjVideoId"`
}

type SongSearchInfoV2Responses struct {
	SongName   []SongSearchInfoV2Response `json:"songName"`
	ArtistName []SongSearchInfoV2Response `json:"artistName"`
	SongNumber []SongSearchInfoV2Response `json:"songNumber"`
	// Near는 찾은 것이 없어 가장 비슷한 이름을 보낼 때만 있다. 옛 앱은 모든 칸을 목록으로 세므로 false를 보내면 안 된다.
	Near bool `json:"near,omitempty"`
}

// SearchSongsV2 godoc
// @Summary      노래 검색 API V2
// @Description  노래 검색 API V2, 노래 제목 또는 아티스트 이름을 검색합니다. \n 검색 결과는 노래 제목, 아티스트 이름, 앨범명, 노래 번호 및 추가적으로 IsKeep여부를 반환합니다.
// @Tags         Search
// @Accept       json
// @Produce      json
// @Param        searchKeyword path string true "검색 키워드"
// @Success      200 {object} pkg.BaseResponseStruct{data=SongSearchInfoV2Responses} "성공"
// @Failure      400 {object} pkg.BaseResponseStruct{data=nil} "실패 - 빈 리스트 반환"
// @Router       /v2/search/{searchKeyword} [get]
// @Security BearerAuth
func SearchSongsV2(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		memberId, exists := c.Get("memberId")
		if !exists {
			pkg.SendToSentryWithStack(c, fmt.Errorf("memberId not found in context"))
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - memberId not found", nil)
			return
		}

		searchKeyword := strings.TrimSpace(c.Param("searchKeyword"))

		var (
			songsWithName    models.SongInfoSlice
			songsWithArtist  models.SongInfoSlice
			songsWithNumber  models.SongInfoSlice
			err1, err2, err3 error
		)

		wg := sync.WaitGroup{}
		wg.Add(3)

		go func() {
			defer wg.Done()
			songsWithName, err1 = searchSongsByName(c.Request.Context(), db, searchKeyword, 10, 0)
		}()

		go func() {
			defer wg.Done()
			songsWithArtist, err2 = searchSongsByArtist(c.Request.Context(), db, searchKeyword, 10, 0)
		}()

		go func() {
			defer wg.Done()
			songsWithNumber, err3 = models.SongInfos(
				qm.Where("song_number::text = ?", searchKeyword),
				qm.Limit(10),
			).All(c.Request.Context(), db)
		}()

		wg.Wait()
		if err1 != nil || err2 != nil || err3 != nil {
			err := err1
			if err == nil {
				err = err2
				if err == nil {
					err = err3
				}
			}
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}

		found := len(songsWithName) + len(songsWithArtist) + len(songsWithNumber)
		if found == 0 {
			var err error
			if songsWithName, songsWithArtist, err = searchNear(c.Request.Context(), db, searchKeyword, 10); err != nil {
				pkg.SendToSentryWithStack(c, err) // 원래 검색은 됐으니 결과 없음으로 답한다
			}
		}

		keepSongMap, err := keptSongSet(c.Request.Context(), db, memberId.(int64))
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}

		response := SongSearchInfoV2Responses{
			SongName:   make([]SongSearchInfoV2Response, 0),
			ArtistName: make([]SongSearchInfoV2Response, 0),
			SongNumber: make([]SongSearchInfoV2Response, 0),
			Near:       found == 0 && len(songsWithName)+len(songsWithArtist) > 0,
		}

		appendSongs := func(target *[]SongSearchInfoV2Response, songs models.SongInfoSlice) {
			for _, song := range songs {
				*target = append(*target, SongSearchInfoV2Response{
					SongNumber:        song.SongNumber,
					SongName:          song.SongName,
					SingerName:        song.ArtistName,
					SongInfoId:        song.SongInfoID,
					Album:             song.Album.String,
					IsMr:              song.IsMR.Bool,
					IsLive:            song.IsLive.Bool,
					MelonLink:         CreateMelonLinkByMelonSongId(song.MelonSongID),
					IsKeep:            keepSongMap[song.SongInfoID],
					LyricsYoutubeLink: song.LyricsVideoLink.String,
					TJYoutubeLink:     song.TJYoutubeLink.String,
					LyricsVideoID:     ExtractVideoID(song.LyricsVideoLink.String),
					TJVideoID:         TJVideoID(song.TJYoutubeLink.String),
				})
			}
		}

		appendSongs(&response.SongName, songsWithName)
		appendSongs(&response.ArtistName, songsWithArtist)
		appendSongs(&response.SongNumber, songsWithNumber)

		logged := searchKeyword
		if hangul.MatchString(logged) { // 띄어쓰기만 다른 검색을 최근 검색어에서 하나로 센다
			logged = noSpaces(logged)
		}
		go func() {
			if err := logSearch(context.Background(), db, memberId.(int64), logged, found); err != nil {
				log.Printf("Error inserting Search Log: %v", err)
			}
		}()

		pkg.BaseResponse(c, http.StatusOK, "ok", response)
	}
}

type SongSearchPageV2Response struct {
	Songs    []SongSearchInfoV2Response `json:"songs"`
	NextPage int                        `json:"nextPage"`
}

// SearchSongsByAristV2 godoc
// @Summary      가수로 노래 검색 API V2
// @Description  가수로 노래 검색 API, 아티스트 이름을 검색합니다. \n 검색 결과는 노래 제목, 아티스트 이름, 앨범명, 노래 번호 및 IsKeep여부를 반환합니다.
// @Tags         Search
// @Accept       json
// @Produce      json
// @Param        keyword query string true "검색 키워드"
// @Param        page query int false "현재 조회할 노래 목록의 쪽수. 입력하지 않는다면 기본값인 1쪽을 조회"
// @Param        size query int false "한번에 조회할 노래 개수. 입력하지 않는다면 기본값인 20개씩 조회"
// @Success      200 {object} pkg.BaseResponseStruct{data=SongSearchPageV2Response} "성공"
// @Failure      400 {object} pkg.BaseResponseStruct{data=nil} "실패"
// @Router       /v2/search/artist-name [get]
// @Security BearerAuth
func SearchSongsByAristV2(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		memberId, exists := c.Get("memberId")
		if !exists {
			pkg.SendToSentryWithStack(c, fmt.Errorf("memberId not found in context"))
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - memberId not found", nil)
			return
		}

		searchKeyword := strings.TrimSpace(c.Query("keyword"))
		if searchKeyword == "" {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - cannot find keyword in query", nil)
			return
		}

		pageValue := c.DefaultQuery("page", defaultSearchPage)
		sizeValue := c.DefaultQuery("size", defaultSearchSize)

		page, err := strconv.Atoi(pageValue)
		if err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - cannot convert page to int", nil)
			return
		}
		size, err := strconv.Atoi(sizeValue)
		if err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - cannot convert size to int", nil)
			return
		}

		offset := (page - 1) * size
		songsWithArtist, err := searchSongsByArtist(c.Request.Context(), db, searchKeyword, size, offset)
		if err == nil && page == 1 && len(songsWithArtist) == 0 { // 비슷한 것을 보인 검색의 전체보기
			_, songsWithArtist, err = searchNear(c.Request.Context(), db, searchKeyword, size)
		}
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}

		keepSongMap, err := keptSongSet(c.Request.Context(), db, memberId.(int64))
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}

		songs := ConvertToSongSearchInfoResponses(songsWithArtist, keepSongMap)
		response := SongSearchPageV2Response{
			Songs:    songs,
			NextPage: page + 1,
		}
		pkg.BaseResponse(c, http.StatusOK, "ok", response)
	}
}

// SearchSongsBySongNameV2 godoc
// @Summary      노래 제목으로 노래 검색 API V2
// @Description  노래 제목으로 노래 검색 API V2, 노래 제목을 검색합니다. \n 검색 결과는 노래 제목, 아티스트 이름, 앨범명, 노래 번호 및 IsKeep여부를 반환합니다.
// @Tags         Search
// @Accept       json
// @Produce      json
// @Param        keyword query string true "검색 키워드"
// @Param        page query int false "현재 조회할 노래 목록의 쪽수. 입력하지 않는다면 기본값인 1쪽을 조회"
// @Param        size query int false "한번에 조회할 노래 개수. 입력하지 않는다면 기본값인 20개씩 조회"
// @Success      200 {object} pkg.BaseResponseStruct{data=SongSearchPageV2Response} "성공"
// @Failure      400 {object} pkg.BaseResponseStruct{data=nil} "실패"
// @Router       /v2/search/song-name [get]
// @Security BearerAuth
func SearchSongsBySongNameV2(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		memberId, exists := c.Get("memberId")
		if !exists {
			pkg.SendToSentryWithStack(c, fmt.Errorf("memberId not found in context"))
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - memberId not found", nil)
			return
		}
		searchKeyword := strings.TrimSpace(c.Query("keyword"))
		if searchKeyword == "" {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - cannot find keyword in query", nil)
			return
		}
		pageValue := c.DefaultQuery("page", defaultSearchPage)
		sizeValue := c.DefaultQuery("size", defaultSearchSize)

		page, err := strconv.Atoi(pageValue)
		if err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - cannot convert page to int", nil)
			return
		}
		size, err := strconv.Atoi(sizeValue)
		if err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - cannot convert size to int", nil)
			return
		}

		offset := (page - 1) * size

		songsWithName, err := searchSongsByName(c.Request.Context(), db, searchKeyword, size, offset)
		if err == nil && page == 1 && len(songsWithName) == 0 { // 비슷한 것을 보인 검색의 전체보기
			songsWithName, _, err = searchNear(c.Request.Context(), db, searchKeyword, size)
		}
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}

		keepSongMap, err := keptSongSet(c.Request.Context(), db, memberId.(int64))
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}

		songs := ConvertToSongSearchInfoResponses(songsWithName, keepSongMap)
		response := SongSearchPageV2Response{
			Songs:    songs,
			NextPage: page + 1,
		}
		pkg.BaseResponse(c, http.StatusOK, "ok", response)
	}
}

// SearchSongsBySongNumberV2 godoc
// @Summary      노래 번호로 노래 검색 API V2
// @Description  노래 번호로 노래 검색 API V2, 노래 번호를 검색합니다. \n 검색 결과는 노래 제목, 아티스트 이름, 앨범명, 노래 번호및 IsKeep여부를 반환합니다.
// @Tags         Search
// @Accept       json
// @Produce      json
// @Param        keyword query string true "검색 키워드"
// @Param        page query int false "현재 조회할 노래 목록의 쪽수. 입력하지 않는다면 기본값인 1쪽을 조회. 현재는 노래 번호가 정확히 일치하는 1개만 반환하기 때문에 무의미"
// @Param        size query int false "한번에 조회할 노래 개수. 입력하지 않는다면 기본값인 20개씩 조회. 현재는 노래 번호가 정확히 일치하는 1개만 반환하기 때문에 무의미"
// @Success      200 {object} pkg.BaseResponseStruct{data=SongSearchPageV2Response} "성공"
// @Failure      400 {object} pkg.BaseResponseStruct{data=nil} "실패"
// @Router       /v2/search/song-number [get]
// @Security BearerAuth
func SearchSongsBySongNumberV2(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		memberId, exists := c.Get("memberId")
		if !exists {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - memberId not found", nil)
			return
		}

		// 검색어를 쿼리 파라미터에서 가져오기
		searchKeyword := c.Query("keyword")
		if searchKeyword == "" {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - cannot find keyword in query", nil)
			return
		}

		pageValue := c.Query("page")
		if pageValue == "" {
			pageValue = defaultSearchPage
		}

		//page를 숫자로 변환
		page, err := strconv.Atoi(pageValue)
		if err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - cannot convert page to int", nil)
			return
		}

		// 노래 번호로 검색
		songsWithNumber, err := models.SongInfos(
			qm.Where("song_number::text = ?", searchKeyword),
		).All(c.Request.Context(), db)
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}

		keepSongMap, err := keptSongSet(c.Request.Context(), db, memberId.(int64))
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}

		songs := ConvertToSongSearchInfoResponses(songsWithNumber, keepSongMap)
		response := SongSearchPageV2Response{
			Songs:    songs,
			NextPage: page + 1,
		}
		// 응답 반환
		pkg.BaseResponse(c, http.StatusOK, "ok", response)
	}
}

func ConvertToSongSearchInfoResponses(songs models.SongInfoSlice, keepSongMap map[int64]bool) []SongSearchInfoV2Response {
	songResponses := make([]SongSearchInfoV2Response, 0, len(songs))

	for _, song := range songs {
		songResponses = append(songResponses, SongSearchInfoV2Response{
			SongNumber:        song.SongNumber,
			SongName:          song.SongName,
			SingerName:        song.ArtistName,
			SongInfoId:        song.SongInfoID,
			Album:             song.Album.String,
			IsMr:              song.IsMR.Bool,
			IsLive:            song.IsLive.Bool,
			MelonLink:         CreateMelonLinkByMelonSongId(song.MelonSongID),
			IsKeep:            keepSongMap[song.SongInfoID],
			LyricsYoutubeLink: song.LyricsVideoLink.String,
			TJYoutubeLink:     song.TJYoutubeLink.String,
			LyricsVideoID:     ExtractVideoID(song.LyricsVideoLink.String),
			TJVideoID:         TJVideoID(song.TJYoutubeLink.String),
		})
	}

	return songResponses
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// searchSongs: col과 closest는 코드 상수만 넘긴다(SQL에 직접 들어간다). kws 중 하나에라도 맞는 곡을 찾는다.
// closest는 검색어(?)에 얼마나 맞는지이고, 똑같이 맞으면 원곡·인기곡이 먼저다. 공백만 있는 검색어는 DB를 조회하지 않는다.
// 제목은 일본 노래를 한국에서 부르는 제목(name_ko)으로도 찾는다. 그렇게만 맞은 곡은 적힌 제목이 맞은 곡 뒤에 둔다.
func searchSongs(ctx context.Context, db *sql.DB, col, closest string, closestTo any, kws []string, limit, offset int) (models.SongInfoSlice, error) {
	if kws[0] == "" {
		return models.SongInfoSlice{}, nil
	}
	contains, prefix := []string{}, []string{}
	for _, kw := range kws {
		esc := likeEscaper.Replace(kw)
		contains, prefix = append(contains, "%"+esc+"%"), append(prefix, esc+"%")
	}
	written := `(replace(` + col + `, ' ', '') ILIKE ANY(?) OR ` + col + `_chosung ILIKE ANY(?))`
	where, whereArgs := written, []any{contains, prefix}
	order, orderArgs := written+` DESC, `+closest+` DESC,
			(coalesce(is_mr, false) OR coalesce(is_live, false)), melon_likes DESC NULLS LAST, song_info_id`, []any{prefix, prefix, closestTo}
	if col == "song_name" {
		where, whereArgs = `(`+written+` OR song_info_id = any(array(select song_info_id from song_foreign_name
			where name_ko <> '' and replace(name_ko, ' ', '') ILIKE ANY(?))))`, append(whereArgs, contains)
		order, orderArgs = `coalesce(`+written+`, false) DESC, `+order, append([]any{contains, prefix}, orderArgs...)
	}
	return models.SongInfos(
		qm.Where(where, whereArgs...),
		qm.OrderBy(order, orderArgs...),
		qm.Limit(limit), qm.Offset(offset),
	).All(ctx, db)
}

var hangul = regexp.MustCompile(`[가-힣ㄱ-ㅎㅏ-ㅣ]`)

// romanMiddleMin: "na" 같은 짧은 말은 거의 모든 발음의 중간에 있어, 이보다 짧으면 앞부분이 같은 발음만 찾는다.
const romanMiddleMin = 4

var asciiPunct = regexp.MustCompile("[!-/:-@\\[-`{-~]")

// bareTitle은 견줄 때 쓰는 제목: 소문자, 빈칸과 문장부호 없음("ME!" = "me"). 부호뿐이면 부호를 남긴다.
func bareTitle(col string) string {
	raw := "lower(replace(" + col + ", ' ', ''))"
	return "coalesce(nullif(regexp_replace(" + raw + ", '" + asciiPunct.String() + "', '', 'g'), ''), " + raw + ")"
}

// searchSongsLatin은 한글이 없는 검색어를 song_info의 col과 song_foreign_name의 names 칸에서 찾는다.
// 앞부분이 같은 곡, 그중에서도 완전히 같은 곡이 먼저다. 다음은 발음만 맞은 곡보다 적힌 이름이 맞은 곡, 원곡, 인기곡이다. 이름 행이 없는 곡의 null은 false로 센다.
// 번체나 악센트가 든 검색어는 searchFold한 글자로도 찾되 적은 그대로 맞은 곡을 맨 앞에 둔다.
// col, names, same은 코드 상수만 넘긴다(SQL에 직접 들어간다). same은 col이 kws(?) 중 하나와 같은지다(부호를 뺀 kws도 함께 들어간다).
func searchSongsLatin(ctx context.Context, db *sql.DB, col string, names []string, same string, kws []string, limit, offset int) (models.SongInfoSlice, error) {
	if kws[0] == "" {
		return models.SongInfoSlice{}, nil
	}
	asTyped := len(kws)
	for _, kw := range kws {
		if fold := searchFold(kw); fold != kw {
			kws = append(kws, fold)
		}
	}
	contains, prefix, exact := []string{}, []string{}, []string{}
	for _, kw := range kws {
		esc := likeEscaper.Replace(kw)
		contains, prefix, exact = append(contains, "%"+esc+"%"), append(prefix, esc+"%"), append(exact, kw)
		if bare := asciiPunct.ReplaceAllString(kw, ""); bare != "" {
			exact = append(exact, bare)
		}
	}
	starts, startArgs := []string{"replace(song_info." + col + ", ' ', '') ilike any(?)"}, []any{prefix}
	equal, equalArgs := []string{same}, []any{exact}
	written, writtenArgs := []string{"replace(song_info." + col + ", ' ', '') ilike any(?)"}, []any{contains}
	typed, typedArgs := []string{"replace(song_info." + col + ", ' ', '') ilike any(?)"}, []any{contains[:asTyped]}
	found, foundArgs := []string{}, []any{contains}
	for _, name := range names {
		squeezed, pattern := "replace(f."+name+", ' ', '')", contains
		if name == "name_roman" && utf8.RuneCountInString(kws[0]) < romanMiddleMin {
			pattern = prefix
		}
		typed, typedArgs = append(typed, squeezed+" ilike any(?)"), append(typedArgs, pattern[:asTyped])
		found, foundArgs = append(found, squeezed+" ilike any(?)"), append(foundArgs, pattern)
		starts, startArgs = append(starts, squeezed+" ilike any(?)"), append(startArgs, prefix)
		equal, equalArgs = append(equal, bareTitle("f."+name)+" = any(?::text[])"), append(equalArgs, exact)
		if name != "name_roman" {
			written, writtenArgs = append(written, squeezed+" ilike any(?)"), append(writtenArgs, contains)
		}
	}
	order := `coalesce(` + strings.Join(starts, " or ") + `, false) desc, coalesce(` + strings.Join(equal, " or ") + `, false) desc, coalesce(` + strings.Join(written, " or ") + `, false) desc,
			(coalesce(song_info.is_mr, false) or coalesce(song_info.is_live, false)), song_info.melon_likes desc nulls last, song_info.song_info_id`
	orderArgs := slices.Concat(startArgs, equalArgs, writtenArgs)
	if len(kws) > asTyped {
		order, orderArgs = "coalesce("+strings.Join(typed, " or ")+", false) desc, "+order, append(typedArgs, orderArgs...)
	}
	return models.SongInfos(
		qm.LeftOuterJoin("song_foreign_name f on f.song_info_id = song_info.song_info_id"),
		// 두 표를 따로 찾아 합친다. 한 조건에 or로 묶으면 이름 색인을 못 쓴다
		qm.Where(`song_info.song_info_id = any(array(select song_info_id from song_info where replace(`+col+`, ' ', '') ilike any(?)
			union all select f.song_info_id from song_foreign_name f where `+strings.Join(found, " or ")+`))`, foundArgs...),
		qm.OrderBy(order, orderArgs...),
		qm.Limit(limit), qm.Offset(offset),
	).All(ctx, db)
}

func noSpaces(s string) string { return strings.Join(strings.Fields(s), "") }

// searchSongsByName은 제목으로 찾는다. 하나도 없으면 "dynamite bts"처럼 제목과 가수를 함께 쓴 것으로 보고 다시 찾는다.
func searchSongsByName(ctx context.Context, db *sql.DB, keyword string, limit, offset int) (models.SongInfoSlice, error) {
	songs, err := searchSongsByTitle(ctx, db, keyword, limit, offset)
	words := searchWords(keyword)
	if err != nil || len(songs) > 0 || len(words) < 2 {
		return songs, err
	}
	if hangul.MatchString(keyword) && !slices.ContainsFunc(words, func(w string) bool { return utf8.RuneCountInString(w) > 1 }) {
		return songs, nil // "더 크"처럼 쓰다 만 한 글자들은 아무 제목에나 맞는다
	}
	if offset > 0 { // 제목으로 나온 검색의 끝 쪽이면 다른 곡을 붙이지 않는다
		if first, err := searchSongsByTitle(ctx, db, keyword, 1, 0); err != nil || len(first) > 0 {
			return songs, err
		}
	}
	return searchSongsByWords(ctx, db, words, limit, offset)
}

func searchSongsByTitle(ctx context.Context, db *sql.DB, keyword string, limit, offset int) (models.SongInfoSlice, error) {
	kw := noSpaces(keyword)
	if !hangul.MatchString(kw) {
		return searchSongsLatin(ctx, db, "song_name", []string{"name_en", "name_roman"},
			bareTitle("song_info.song_name")+" = any(?::text[])", []string{strings.ToLower(kw)}, limit, offset)
	}
	return searchSongs(ctx, db, "song_name", "similarity(song_name, ?)", kw, []string{kw}, limit, offset)
}

// searchWords는 부호를 뺀 낱말들이다. "dynamite by bts"의 by는 뺀다.
func searchWords(keyword string) []string {
	words := []string{}
	for _, w := range strings.Fields(strings.ToLower(keyword)) {
		if w = asciiPunct.ReplaceAllString(w, ""); w != "" && w != "by" {
			words = append(words, w)
		}
	}
	return words
}

// wordPatterns는 낱말들을 적은 그대로와 searchFold한 글자로 찾을 모양이다. 뒤엣것은 앞엣것과 같을 수 있다.
func wordPatterns(words []string) (typed, folded []string) {
	for _, w := range words {
		typed, folded = append(typed, "%"+w+"%"), append(folded, "%"+searchFold(w)+"%")
	}
	return typed, folded
}

// searchSongsByWords는 모든 낱말이 제목이나 가수에 있고, 하나는 제목에 있는 곡을 찾는다. 가수만 맞는 곡은 가수 검색의 몫이다.
// shortcut: 색인 없이 모든 곡을 본다(7만 곡에 0.3초). 이 검색이 잦아지면 이름을 합친 칸과 색인을 만든다.
func searchSongsByWords(ctx context.Context, db *sql.DB, words []string, limit, offset int) (models.SongInfoSlice, error) {
	patterns, folded := wordPatterns(words)
	bare := func(text string) string {
		return "regexp_replace(" + text + ", '" + asciiPunct.String() + "', '', 'g')"
	}
	const title = `concat_ws(' ', song_info.song_name, f.name_en, f.name_roman, f.name_ko)`
	const all = title + ` || ' ' || concat_ws(' ', song_info.artist_name, f.artist_en)`
	where, args := bare(all)+` ilike all(?::text[]) and `+bare(title)+` ilike any(?::text[])`, []any{patterns, patterns}
	if !slices.Equal(patterns, folded) {
		where, args = where+" or "+where, append(args, folded, folded)
	}
	return models.SongInfos(
		qm.LeftOuterJoin("song_foreign_name f on f.song_info_id = song_info.song_info_id"),
		qm.Where(where, args...),
		qm.OrderBy(`(coalesce(song_info.is_mr, false) or coalesce(song_info.is_live, false)), song_info.melon_likes desc nulls last, length(song_info.song_name), song_info.song_info_id`),
		qm.Limit(limit), qm.Offset(offset),
	).All(ctx, db)
}

// artistWordsMax: 낱말마다 조건이 늘어 긴 글을 넣으면 몇 초씩 걸린다. 이보다 긴 가수 이름은 순서를 바꿔 찾지 않는다.
const artistWordsMax = 8

// searchSongsByArtist는 가수로 찾는다. 하나도 없으면 "Utada Hikaru"처럼 성과 이름의 순서가 다른 것으로 보고 다시 찾는다.
func searchSongsByArtist(ctx context.Context, db *sql.DB, keyword string, limit, offset int) (models.SongInfoSlice, error) {
	songs, err := searchSongsByArtistName(ctx, db, keyword, limit, offset)
	words := searchWords(keyword)
	if err != nil || len(songs) > 0 || len(words) < 2 || len(words) > artistWordsMax {
		return songs, err
	}
	if offset > 0 { // 이름 그대로 나온 검색의 끝 쪽이면 다른 곡을 붙이지 않는다
		if first, err := searchSongsByArtistName(ctx, db, keyword, 1, 0); err != nil || len(first) > 0 {
			return songs, err
		}
	}
	return searchSongsByArtistWords(ctx, db, words, limit, offset)
}

// searchSongsByArtistWords는 모든 낱말이 가수의 이름 하나에 온전한 낱말로 든 곡을 찾는다. "my you"는 Lim Young Woong이 아니다.
func searchSongsByArtistWords(ctx context.Context, db *sql.DB, words []string, limit, offset int) (models.SongInfoSlice, error) {
	typed, folded := wordPatterns(words)
	found, args := []string{}, []any{}
	for _, from := range []struct{ table, col string }{{"song_info", "artist_name"}, {"song_foreign_name", "artist_en"}} {
		for _, patterns := range [][]string{typed, folded} {
			every := []string{} // ilike all(배열)은 이름 색인을 못 쓴다
			for _, p := range patterns {
				word := strings.Trim(p, "%")
				every = append(every, "replace("+from.col+", ' ', '') ilike ? and "+from.col+" ~* ?") // 색인은 앞의 조건이 쓴다
				args = append(args, p, "(^|[^a-z0-9])"+regexp.QuoteMeta(word)+"($|[^a-z0-9])")
			}
			found = append(found, "select song_info_id from "+from.table+" where "+strings.Join(every, " and "))
		}
	}
	return models.SongInfos(
		qm.Where("song_info_id = any(array("+strings.Join(found, " union all ")+"))", args...),
		qm.OrderBy(`(coalesce(is_mr, false) or coalesce(is_live, false)), melon_likes desc nulls last, song_info_id`),
		qm.Limit(limit), qm.Offset(offset),
	).All(ctx, db)
}

func searchSongsByArtistName(ctx context.Context, db *sql.DB, keyword string, limit, offset int) (models.SongInfoSlice, error) {
	kws := []string{strings.ToLower(noSpaces(keyword))}
	if alias := airec.ArtistAlias(keyword); alias != "" {
		kws = append(kws, strings.ToLower(noSpaces(alias))) // "비투비"로 찾아도 BTOB로 등록된 곡이 나온다
	}
	// 괄호 앞(피처링·소속 그룹을 뺀) 가수 중에 검색어와 같은 이름이 있는지
	const sameArtist = `(string_to_array(split_part(lower(replace(artist_name, ' ', '')), '(', 1), ',') && ?::text[])`
	if !hangul.MatchString(keyword) {
		return searchSongsLatin(ctx, db, "artist_name", []string{"artist_en"}, sameArtist, kws, limit, offset)
	}
	return searchSongs(ctx, db, "artist_name", sameArtist,
		kws, kws, limit, offset)
}
