package handler

import (
	"SingSong-Server/internal/airec"
	"SingSong-Server/internal/game"
	"SingSong-Server/internal/pkg"
	"context"
	"crypto/sha1"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

type CardGenre struct {
	Name  string  `json:"name"`
	Ratio float64 `json:"ratio"`
}

type CardSong struct {
	SongID     int64  `json:"songId"`
	SongName   string `json:"songName"`
	SingerName string `json:"singerName"`
	Album      string `json:"album"`
}

type CardStats struct {
	Ready     bool        `json:"ready"`
	Genres    []CardGenre `json:"genres"`
	Artists   []string    `json:"artists"`
	TopSongs  []CardSong  `json:"topSongs"`
	SungCount int         `json:"sungCount"`
	KeptCount int         `json:"keptCount"`
}

const cardMinSongs = 3

type scored struct {
	CardSong
	genre string
	score int
	last  time.Time
}

// cardStats scores the member's sung (x3) and kept (+1) songs, skipping deleted and UNKNOWN ones.
func cardStats(ctx context.Context, db *sql.DB, memberID int64) (CardStats, error) {
	out := CardStats{Genres: []CardGenre{}, Artists: []string{}, TopSongs: []CardSong{}}
	rows, err := db.QueryContext(ctx, `
		with sung as (
			select song_info_id, count(*) n, max(created_at) t from member_action
			where member_id = $1 and action_type = 'SING' and deleted_at is null group by song_info_id),
		kept as (
			select ks.song_info_id, max(ks.created_at) t from keep_song ks
			join keep_list kl on kl.keep_list_id = ks.keep_list_id
			where kl.member_id = $1 and kl.deleted_at is null and ks.deleted_at is null group by ks.song_info_id)
		select s.song_info_id, coalesce(s.song_name,''), coalesce(s.artist_name,''), coalesce(s.album,''), coalesce(s.genre,''),
			coalesce(sung.n,0), kept.song_info_id is not null, coalesce(greatest(sung.t, kept.t), 'epoch')
		from song_info s
		left join sung on sung.song_info_id = s.song_info_id
		left join kept on kept.song_info_id = s.song_info_id
		where s.deleted_at is null and (sung.n is not null or kept.song_info_id is not null)
			and not exists (select 1 from member_action u where u.member_id = $1 and u.song_info_id = s.song_info_id
				and u.action_type = 'UNKNOWN' and u.deleted_at is null)`, memberID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	var songs []scored
	for rows.Next() {
		var s scored
		var sung int
		var kept bool
		if err := rows.Scan(&s.SongID, &s.SongName, &s.SingerName, &s.Album, &s.genre, &sung, &kept, &s.last); err != nil {
			return out, err
		}
		s.score = sung * 3
		if sung > 0 {
			out.SungCount++
		}
		if kept {
			s.score++
			out.KeptCount++
		}
		songs = append(songs, s)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	if len(songs) < cardMinSongs {
		out.SungCount, out.KeptCount = 0, 0
		return out, nil
	}
	out.Ready = true

	sort.Slice(songs, func(i, j int) bool {
		if songs[i].score != songs[j].score {
			return songs[i].score > songs[j].score
		}
		if !songs[i].last.Equal(songs[j].last) {
			return songs[i].last.After(songs[j].last)
		}
		return songs[i].SongID < songs[j].SongID
	})
	genreScore, artistScore := map[string]int{}, map[string]int{}
	artists := []string{} // first-seen order in the ranked songs, so ties match the top songs
	for i, s := range songs {
		if i < 3 {
			out.TopSongs = append(out.TopSongs, s.CardSong)
		}
		if s.SingerName != "" {
			if _, seen := artistScore[s.SingerName]; !seen {
				artists = append(artists, s.SingerName)
			}
			artistScore[s.SingerName] += s.score
		}
		for _, g := range strings.Split(s.genre, ",") {
			if g = strings.TrimSpace(g); g != "" {
				genreScore[g] += s.score
			}
		}
	}
	sort.SliceStable(artists, func(i, j int) bool { return artistScore[artists[i]] > artistScore[artists[j]] })
	if len(artists) > 3 {
		artists = artists[:3]
	}
	out.Artists = artists
	names := topNames(genreScore, 3)
	total := 0
	for _, n := range names {
		total += genreScore[n]
	}
	if total == 0 {
		return out, nil
	}
	// largest-remainder rounding so the shown percents add up to exactly 100
	pct, rem, left := make([]int, len(names)), make([]int, len(names)), 100
	for i, n := range names {
		pct[i], rem[i] = genreScore[n]*100/total, genreScore[n]*100%total
		left -= pct[i]
	}
	order := make([]int, len(names))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return rem[order[a]] > rem[order[b]] })
	for _, i := range order[:left] {
		pct[i]++
	}
	for i, n := range names {
		out.Genres = append(out.Genres, CardGenre{Name: n, Ratio: float64(pct[i]) / 100})
	}
	return out, nil
}

// topNames returns up to n keys by score desc, ties by name asc.
func topNames(m map[string]int, n int) []string {
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	sort.Slice(names, func(i, j int) bool {
		if m[names[i]] != m[names[j]] {
			return m[names[i]] > m[names[j]]
		}
		return names[i] < names[j]
	})
	if len(names) > n {
		names = names[:n]
	}
	return names
}

type MyCardResponse struct {
	CardStats
	Nickname string `json:"nickname"`
	OneLine  string `json:"oneLine"`
}

type cardLine struct {
	Nickname string `json:"nickname"`
	OneLine  string `json:"oneLine"`
}

var cardAITimeout = 8 * time.Second // var so tests can shorten it

const cardSystem = "너는 노래방 취향 카드에 붙일 별명을 짓는 작가야. 한국어로, 장난스럽고 칭찬하는 말투로 써. " +
	"비꼬기, 외모 언급, 노래 실력 깎아내리기는 절대 하지 마. 별명은 12자 이내, 한 줄 소개는 40자 이내로."

// cardLangs is what the AI is told to write in for an app that is not in Korean.
var cardLangs = map[string]string{"en": "English", "vi": "Vietnamese", "th": "Thai", "id": "Indonesian",
	"zh": "Simplified Chinese", "zh-TW": "Traditional Chinese as used in Taiwan", "ja": "Japanese"}

func cardSystemIn(lang string) string {
	if lang == "" {
		return cardSystem
	}
	return "You write the nickname on someone's karaoke taste card. Write in " + cardLangs[lang] + " only, playful and complimentary. " +
		"Never be sarcastic, never mention looks, never put down their singing. " +
		"The nickname is at most 20 characters, the one-line intro at most 60 characters."
}

var cardSchema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"nickname": map[string]any{"type": "string"},
		"oneLine":  map[string]any{"type": "string"},
	},
	"required": []string{"nickname", "oneLine"},
}

// ruleNicknames is ordered: stored genres are often compound ("R&B/Soul"), so the first substring hit wins (J-POP before POP).
var ruleNicknames = []struct{ key, nick string }{
	{"발라드", "감성 발라더"}, {"댄스", "분위기 메이커"}, {"랩", "랩 좀 하는 사람"}, {"힙합", "랩 좀 하는 사람"},
	{"R&B", "그루브 장인"}, {"록", "샤우팅 담당"}, {"메탈", "샤우팅 담당"}, {"인디", "숨은 명곡 수집가"},
	{"트로트", "흥 부자"}, {"J-POP", "제이팝 덕후"}, {"POP", "팝송 장인"},
}

// ruleNickname is the no-AI fallback: first genre picks the nickname, top artist the one-liner.
func ruleNickname(s CardStats) (nickname, oneLine string) {
	nickname = "노래방 만능캐"
	if len(s.Genres) > 0 {
		for _, r := range ruleNicknames {
			if strings.Contains(s.Genres[0].Name, r.key) {
				nickname = r.nick
				break
			}
		}
	}
	oneLine = "뭐든 잘 부르는 사람"
	if len(s.Artists) > 0 && s.Artists[0] != "" {
		a := s.Artists[0]
		rs := []rune(a)
		r := rs[len(rs)-1]
		josa := "를"
		if r >= 0xAC00 && r <= 0xD7A3 && (r-0xAC00)%28 != 0 {
			josa = "을"
		}
		oneLine = a + josa + " 자주 부르는 사람"
	}
	return
}

// cardHash fingerprints what the AI sees (genres, artists, top song ids) so unchanged taste hits the cache.
func cardHash(s CardStats) string {
	var b strings.Builder
	for _, g := range s.Genres {
		fmt.Fprintf(&b, "%s:%v,", g.Name, g.Ratio)
	}
	b.WriteString("|" + strings.Join(s.Artists, ",") + "|")
	for _, t := range s.TopSongs {
		fmt.Fprintf(&b, "%d,", t.SongID)
	}
	return fmt.Sprintf("%x", sha1.Sum([]byte(b.String())))[:12]
}

// cardPrompt carries only genre names/ratios, artist names and song titles.
func cardPrompt(s CardStats) string {
	var b strings.Builder
	b.WriteString("장르:")
	for _, g := range s.Genres {
		fmt.Fprintf(&b, " %s %d%%,", g.Name, int(g.Ratio*100+0.5))
	}
	b.WriteString("\n가수: " + strings.Join(s.Artists, ", ") + "\n곡:")
	for _, t := range s.TopSongs {
		b.WriteString(" " + t.SongName + ",")
	}
	return b.String()
}

func validCardLine(l cardLine, lang string) bool {
	maxName, maxLine := 12, 40
	if lang != "" { // the same words take more letters
		maxName, maxLine = 24, 70
	}
	n, o := strings.TrimSpace(l.Nickname), strings.TrimSpace(l.OneLine)
	return n != "" && o != "" && utf8.RuneCountInString(n) <= maxName && utf8.RuneCountInString(o) <= maxLine
}

// cardLineFor returns the AI line (cached, once per KST day) or the rule line; any AI/Redis failure goes to Sentry.
func cardLineFor(c *gin.Context, rdb *redis.Client, gem *airec.Gemini, now time.Time, memberID int64, s CardStats, lang string) cardLine {
	rn, ro := ruleNickname(s)
	rule := cardLine{rn, ro}
	if gem == nil {
		return rule
	}
	ctx := c.Request.Context()
	prefix := fmt.Sprintf("card:%d:", memberID)
	if lang != "" {
		prefix += lang + ":"
	}
	cacheKey, dayKey, lastKey := prefix+cardHash(s), prefix+"day:"+game.KSTDate(now), prefix+"last"
	fail := func(err error) cardLine { pkg.SendToSentryWithStack(c, err); return rule }

	read := func(key string) (cardLine, bool, error) {
		raw, err := rdb.Get(ctx, key).Result()
		if errors.Is(err, redis.Nil) {
			return cardLine{}, false, nil
		}
		var l cardLine
		if err == nil {
			err = json.Unmarshal([]byte(raw), &l)
		}
		return l, err == nil, err
	}
	if l, ok, err := read(cacheKey); err != nil {
		return fail(err)
	} else if ok {
		return l
	}
	// Claim the day before calling the AI: failed or concurrent calls must not trigger a second one.
	claimed, err := rdb.SetNX(ctx, dayKey, 1, 24*time.Hour).Result()
	if err != nil {
		return fail(err)
	}
	if !claimed {
		l, ok, err := read(lastKey)
		if err != nil {
			return fail(err)
		}
		if !ok {
			return rule
		}
		return l
	}

	aiCtx, cancel := context.WithTimeout(ctx, cardAITimeout)
	defer cancel()
	out, err := gem.GenerateJSON(aiCtx, cardSystemIn(lang), cardPrompt(s), cardSchema)
	if err != nil {
		return fail(err)
	}
	var l cardLine
	if err := json.Unmarshal(out, &l); err != nil {
		return fail(err)
	}
	if !validCardLine(l, lang) {
		return fail(errors.New("card nickname: AI output failed validation"))
	}
	l.Nickname, l.OneLine = strings.TrimSpace(l.Nickname), strings.TrimSpace(l.OneLine)
	val, _ := json.Marshal(l)
	pipe := rdb.Pipeline()
	pipe.Set(ctx, cacheKey, val, 24*time.Hour)
	pipe.Set(ctx, lastKey, val, 30*24*time.Hour)
	if _, err := pipe.Exec(ctx); err != nil {
		pkg.SendToSentryWithStack(c, err) // the line is valid, so still return it
	}
	return l
}

// MyCard godoc
// @Summary      내 노래방 카드
// @Description  부른 곡·킵한 곡으로 만든 취향 카드와 AI 별명입니다. 곡이 3개 미만이면 ready=false이고 별명은 비어 있습니다. AI가 안 되면 규칙 별명입니다. 비회원은 401입니다.
// @Tags         Card
// @Produce      json
// @Security     BearerAuth
// @Param        lang  query  string  false  "별명과 한 줄의 언어: en, vi, th, id. 없으면 한국어. 규칙 별명은 늘 한국어"
// @Success      200 {object} MyCardResponse
// @Router       /api/v1/me/card [get]
func MyCard(db *sql.DB, rdb *redis.Client, gem *airec.Gemini, now func() time.Time) gin.HandlerFunc {
	return func(c *gin.Context) {
		memberID := c.GetInt64("memberId")
		if memberID <= 0 {
			pkg.BaseResponse(c, http.StatusUnauthorized, "unauthorized", nil)
			return
		}
		stats, err := cardStats(c.Request.Context(), db, memberID)
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - card", nil)
			return
		}
		resp := MyCardResponse{CardStats: stats}
		if stats.Ready {
			l := cardLineFor(c, rdb, gem, now(), memberID, stats, appLang(c.Query("lang")))
			resp.Nickname, resp.OneLine = l.Nickname, l.OneLine
		}
		pkg.BaseResponse(c, http.StatusOK, "success", resp)
	}
}
