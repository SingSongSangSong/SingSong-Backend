package handler

import (
	"bytes"
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"encoding/xml"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"SingSong-Server/internal/pkg"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

// 외국인용 웹 화면. 로그인과 쿠키가 없고, 고른 곡은 링크와 그 폰에만 있다. 곡은 singSongs.go.

const (
	singPerMinute  = 600 // IP당. 통신사나 코노 와이파이는 여럿이 한 IP를 쓴다
	singArtistsTop = 30
	singArtistMin  = 10 // 첫 화면 단추가 되는 곡 수
)

var (
	singLangs  = []string{"en", "vi", "th", "id", "zh", "zh-TW", "ja"} // zh는 간체, zh-TW는 번체
	singEvents = []string{"home", "artist", "list", "find", "number", "card", "share", "mine", "guide"}
	singTabs   = []singTab{{"KOR", "K-pop", "kpop"}, {"ENG", "Pop", "pop"}, {"JPN", "J-pop", "jpop"}, {"CHN", "中文歌", "cpop"}}
	singSetRe  = regexp.MustCompile(`^\d{1,9}(-\d{1,9}){0,4}$`)
	singHantRe = regexp.MustCompile(`^zh-(hant|tw|hk|mo)`) // 번체를 쓰는 곳. zh-hans-hk는 간체다
	singBotRe  = regexp.MustCompile(`(?i)bot|crawl|spider|preview`)

	//go:embed web/sing.html
	singHTML string
	//go:embed web/sing_text.json
	singTextJSON []byte
	//go:embed web/sing_card.png
	singCardPNG []byte

	singPage = template.Must(template.New("sing").Parse(singHTML))
	singText = loadPageText(singTextJSON)
)

// singTab is a tab on the first page: the code in ?c=, its name and the kind of its starter songs.
type singTab struct{ code, name, kind string }

// loadPageText turns {문구: {언어: 글}} into {언어: {문구: 글}}.
func loadPageText(raw []byte) map[string]map[string]string {
	var byKey map[string]map[string]string
	if err := json.Unmarshal(raw, &byKey); err != nil {
		panic(err) // 빌드에 든 파일이라 테스트에서 드러난다
	}
	out := map[string]map[string]string{}
	for key, texts := range byKey {
		for lang, text := range texts {
			if out[lang] == nil {
				out[lang] = map[string]string{}
			}
			out[lang][key] = text
		}
	}
	return out
}

// singLang is ?lang=, else the first language of the browser that we have, else English.
func singLang(c *gin.Context) string { return pageLang(c, singLangs, "en") }

// pageLang picks from langs. none is for a request that names no language, as a link preview does.
func pageLang(c *gin.Context, langs []string, none string) string {
	if lang := c.Query("lang"); slices.Contains(langs, lang) {
		return lang
	}
	if c.GetHeader("Accept-Language") == "" {
		return none
	}
	for _, part := range strings.Split(c.GetHeader("Accept-Language"), ",") {
		tag, _, _ := strings.Cut(strings.TrimSpace(part), ";")
		tag = strings.ToLower(tag)
		lang, _, _ := strings.Cut(tag, "-")
		if lang == "in" { // 옛 안드로이드의 인도네시아어
			lang = "id"
		}
		if lang == "zh" && singHantRe.MatchString(tag) {
			lang = "zh-TW"
		}
		if slices.Contains(langs, lang) {
			return lang
		}
	}
	return "en"
}

// appLang is the language an app sent: one of singLangs, or empty for Korean and for old apps that send none.
func appLang(lang string) string {
	if slices.Contains(singLangs, lang) {
		return lang
	}
	return ""
}

type singLink struct {
	Name, URL, Code string
	On              bool
}

type sing struct {
	db      *sql.DB
	rdb     *redis.Client
	now     func() time.Time
	artists func(context.Context) (*singArtists, error)
}

// SingRoutes adds the pages for visitors who cannot read Hangul. The gateway only passes /api.
func SingRoutes(r gin.IRouter, db *sql.DB, rdb *redis.Client, now func() time.Time) {
	s := &sing{db, rdb, now, cachedSingArtists(db, now)}
	r.GET("/api/sitemap.xml", s.sitemap) // /api에 있어야 그 아래 주소를 다 적을 수 있다
	g := r.Group("/api/sing")
	g.GET("", s.home)
	g.GET("/guide", s.guide)
	g.GET("/a/:artist", s.artist)
	g.GET("/s/:ids", s.setlist)
	g.GET("/card.png", func(c *gin.Context) {
		c.Header("Cache-Control", "public, max-age=86400")
		c.Data(http.StatusOK, "image/png", singCardPNG)
	})
	g.POST("/songs", s.find)
	g.POST("/count", s.count)
}

// write fills in what every page needs. path is the page's own address, without the language.
func (s *sing) write(c *gin.Context, status int, page, path string, data gin.H) {
	lang := singLang(c)
	q := ""
	if c.Query("lang") == lang {
		q = "?lang=" + lang // 직접 고른 언어는 다음 화면까지 따라간다
	}
	langs := []singLink{}
	for i, name := range []string{"English", "Tiếng Việt", "ไทย", "Bahasa Indonesia", "简体中文", "繁體中文", "日本語"} {
		langs = append(langs, singLink{name, path + "?lang=" + singLangs[i], singLangs[i], singLangs[i] == lang})
	}
	all := gin.H{"Page": page, "Lang": lang, "Q": q, "T": singText[lang], "Langs": langs, "Origin": "https://" + c.Request.Host, "Path": path, "Songs": []singSong{}}
	for k, v := range data {
		all[k] = v
	}
	var body bytes.Buffer
	if err := singPage.Execute(&body, all); err != nil {
		webReport(c, err)
		c.String(http.StatusInternalServerError, singText[lang]["error"])
		return
	}
	c.Header("Cache-Control", "no-cache")
	c.Header("Vary", "Accept-Language")
	c.Data(status, "text/html; charset=utf-8", body.Bytes())
}

func (s *sing) fail(c *gin.Context, err error) {
	webReport(c, err)
	c.String(http.StatusInternalServerError, singText[singLang(c)]["error"])
}

// topArtists are the artists with a button on the first page.
func topArtists(artists *singArtists) []singLink {
	top := []singLink{}
	for _, a := range artists.list {
		if a.KPop && a.Songs >= singArtistMin && len(top) < singArtistsTop {
			top = append(top, singLink{Name: a.Name, URL: "/api/sing/a/" + url.PathEscape(a.Slug)})
		}
	}
	return top
}

// sitemap lists the pages a search engine should know, once for each language.
func (s *sing) sitemap(c *gin.Context) {
	artists, err := s.artists(c.Request.Context())
	if err != nil {
		s.fail(c, err)
		return
	}
	type loc struct {
		Loc string `xml:"loc"`
	}
	set := struct {
		XMLName xml.Name `xml:"http://www.sitemaps.org/schemas/sitemap/0.9 urlset"`
		URLs    []loc    `xml:"url"`
	}{}
	for _, page := range append([]singLink{{URL: "/api/sing"}, {URL: "/api/sing/guide"}}, topArtists(artists)...) {
		set.URLs = append(set.URLs, loc{"https://" + c.Request.Host + page.URL})
		for _, lang := range singLangs {
			set.URLs = append(set.URLs, loc{"https://" + c.Request.Host + page.URL + "?lang=" + lang})
		}
	}
	c.XML(http.StatusOK, set)
}

func (s *sing) guide(c *gin.Context) {
	text := singText[singLang(c)]
	s.write(c, http.StatusOK, "guide", "/api/sing/guide", gin.H{"Title": text["guideTitle"], "About": text["guideLead"]})
}

func (s *sing) home(c *gin.Context) {
	artists, err := s.artists(c.Request.Context())
	if err != nil {
		s.fail(c, err)
		return
	}
	starters, err := starterIDs(c.Request.Context(), s.db)
	if err != nil { // 표가 없거나 못 읽으면 좋아요 순으로 보인다
		webReport(c, err)
	}
	lang := singLang(c)
	shown := slices.DeleteFunc(slices.Clone(singTabs), func(t singTab) bool { return t.code == "CHN" && len(starters[t.kind]) == 0 })
	at := slices.IndexFunc(shown, func(t singTab) bool { return t.code == strings.ToUpper(c.Query("c")) })
	if at < 0 {
		own := map[string]string{"ja": "JPN", "zh": "CHN", "zh-TW": "CHN"}[lang]
		at = max(0, slices.IndexFunc(shown, func(t singTab) bool { return t.code == own }))
	}
	var songs []singSong
	if ids := starters[shown[at].kind]; len(ids) > 0 {
		songs, err = pickSing(c.Request.Context(), s.db, artists, ids)
	} else {
		songs, err = popularSing(c.Request.Context(), s.db, artists, shown[at].code)
	}
	if err != nil {
		s.fail(c, err)
		return
	}
	tabs := []singLink{}
	for i, t := range shown {
		link := "/api/sing?c=" + strings.ToLower(t.code)
		if c.Query("lang") == lang {
			link += "&lang=" + lang
		}
		tabs = append(tabs, singLink{Name: t.name, URL: link, On: i == at})
	}
	s.write(c, http.StatusOK, "home", "/api/sing", gin.H{"Title": singText[lang]["homeTitle"], "Songs": songs, "Artists": topArtists(artists), "ArtistsFirst": shown[at].code == "KOR", "Tabs": tabs})
}

func (s *sing) artist(c *gin.Context) {
	ctx, text := c.Request.Context(), singText[singLang(c)]
	artists, err := s.artists(ctx)
	if err != nil {
		s.fail(c, err)
		return
	}
	a := artists.bySlug[singSlug(c.Param("artist"))]
	if a == nil {
		a, _ = artists.find(c.Param("artist")) // 한글 이름
	}
	if a == nil {
		s.write(c, http.StatusNotFound, "none", "/api/sing", gin.H{"Title": text["noArtist"]})
		return
	}
	songs, err := artistSing(ctx, s.db, artists, a)
	if err != nil {
		s.fail(c, err)
		return
	}
	about := []string{}
	for _, x := range songs[:min(5, len(songs))] {
		about = append(about, x.Title+" "+strconv.Itoa(x.Number))
	}
	s.write(c, http.StatusOK, "artist", "/api/sing/a/"+url.PathEscape(a.Slug), gin.H{"Title": strings.ReplaceAll(text["artistTitle"], "{artist}", a.Name), "Artist": a.Name, "About": strings.Join(about, ", "), "Search": strings.ReplaceAll(text["artistSearch"], "{artist}", a.Name),
		"Count": strings.ReplaceAll(text["songCount"], "{n}", strconv.Itoa(len(songs))), "Songs": songs})
}

func (s *sing) setlist(c *gin.Context) {
	ctx, ids := c.Request.Context(), []int64{}
	if singSetRe.MatchString(c.Param("ids")) {
		for _, part := range strings.Split(c.Param("ids"), "-") {
			id, _ := strconv.ParseInt(part, 10, 64) // 위에서 숫자 9자리까지로 걸렀다
			ids = append(ids, id)
		}
	}
	artists, err := s.artists(ctx)
	if err != nil {
		s.fail(c, err)
		return
	}
	songs, err := pickSing(ctx, s.db, artists, ids)
	if err != nil {
		s.fail(c, err)
		return
	}
	if len(songs) == 0 {
		c.Redirect(http.StatusFound, "/api/sing")
		return
	}
	who, artist, back, titles, kept := "K-POP", "", "/api/sing", []string{}, []string{}
	if a := artists.bySlug[songs[0].ArtistSlug]; a != nil && !slices.ContainsFunc(songs, func(x singSong) bool { return x.ArtistSlug != a.Slug }) {
		who, artist, back = strings.ToUpper(a.Name), a.Name, "/api/sing/a/"+url.PathEscape(a.Slug)
	}
	for _, x := range songs {
		titles, kept = append(titles, x.Title), append(kept, strconv.FormatInt(x.ID, 10))
	}
	s.write(c, http.StatusOK, "list", "/api/sing/s/"+strings.Join(kept, "-"), gin.H{"Title": "MY " + who + " SETLIST", "Who": who, "Artist": artist, "Mixed": artist == "",
		"About": strings.Join(titles, ", "), "Back": back, "Songs": songs, "QR": template.JS(qrcodeJS)})
}

// limited counts one request of this IP and writes a 429 when it made too many this minute.
func (s *sing) limited(c *gin.Context, what string) bool {
	if roomCount(c, s.rdb, "sing:"+what+":"+clientIP(c)+":"+s.now().UTC().Format("200601021504"), 2*time.Minute) <= singPerMinute {
		return false
	}
	pkg.BaseResponse(c, http.StatusTooManyRequests, "error - too many requests", nil)
	return true
}

// find is a POST because the gateway logs the full URL.
func (s *sing) find(c *gin.Context) {
	var body struct {
		Q string `json:"q"`
	}
	if !webBody(c, &body) {
		return
	}
	q := strings.TrimSpace(strings.ReplaceAll(body.Q, "\x00", "")) // Postgres rejects NUL
	if utf8.RuneCountInString(q) > roomQueryMax {
		pkg.BaseResponse(c, http.StatusBadRequest, "error - q is too long", nil)
		return
	}
	if s.limited(c, "find") {
		return
	}
	found := singFound{Titles: []singSong{}, Artists: []singSong{}}
	if q != "" {
		artists, err := s.artists(c.Request.Context())
		if err == nil {
			found, err = findSing(c.Request.Context(), s.db, artists, q)
		}
		if err != nil {
			webFail(c, err)
			return
		}
	}
	pkg.BaseResponse(c, http.StatusOK, "success", found)
}

// count adds one to today's number for this event and language. Nothing about the visitor is kept.
func (s *sing) count(c *gin.Context) {
	var body struct {
		Event string `json:"event"`
		Lang  string `json:"lang"`
	}
	if !webBody(c, &body) {
		return
	}
	if !slices.Contains(singEvents, body.Event) || !slices.Contains(singLangs, body.Lang) {
		pkg.BaseResponse(c, http.StatusBadRequest, "error - unknown event", nil)
		return
	}
	if s.limited(c, "count") {
		return
	}
	if !singBotRe.MatchString(c.Request.UserAgent()) {
		if _, err := s.db.ExecContext(c.Request.Context(), `insert into sing_web_count (day, lang, event, n) values ($1, $2, $3, 1)
			on conflict (day, lang, event) do update set n = sing_web_count.n + 1`, s.now().In(konoKST).Format("2006-01-02"), body.Lang, body.Event); err != nil {
			log.Printf("sing count: %v", err)
		}
	}
	c.Status(http.StatusNoContent)
}
