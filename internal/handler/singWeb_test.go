package handler

import (
	"SingSong-Server/internal/pkg"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 모든 언어가 있고 {n} 같은 자리가 번역에서 빠지지 않았다. 화면이 쓰는 문구가 파일에 다 있다.
func TestSingText(t *testing.T) {
	hole := regexp.MustCompile(`\{\w+\}`)
	holes := func(s string) []string { h := hole.FindAllString(s, -1); slices.Sort(h); return h }
	for _, lang := range singLangs {
		assert.Len(t, singText[lang], len(singText["en"]), lang)
		for key, en := range singText["en"] {
			assert.NotEmpty(t, singText[lang][key], "%s %s", lang, key)
			assert.Equal(t, holes(en), holes(singText[lang][key]), "%s %s", lang, key)
		}
	}
	for _, m := range regexp.MustCompile(`\.T\.(\w+)|\bT\.(\w+)`).FindAllStringSubmatch(singHTML, -1) {
		assert.Contains(t, singText["en"], m[1]+m[2])
	}
}

func TestSingLang(t *testing.T) {
	for _, tc := range []struct{ query, header, want string }{
		{"", "", "en"}, {"", "th-TH,th;q=0.9,en;q=0.8", "th"}, {"", "ko-KR,ko;q=0.9,en-US;q=0.8", "en"}, {"", "ko", "en"},
		{"", "in-ID", "id"}, {"", "fr,vi;q=0.5", "vi"}, {"", "ja-JP,ja;q=0.9,en;q=0.8", "ja"}, {"?lang=ja", "th", "ja"}, {"?lang=vi", "th", "vi"}, {"?lang=xx", "th", "th"}, {"", ";;,,q=", "en"},
		{"", "zh-CN,zh;q=0.9,en;q=0.8", "zh"}, {"", "zh-TW,zh;q=0.9", "zh-TW"}, {"", "zh-HK", "zh-TW"}, {"", "zh-Hant-MO", "zh-TW"},
		{"", "zh-Hans-HK", "zh"}, {"", "zh", "zh"}, {"?lang=zh-TW", "zh-CN", "zh-TW"}, {"?lang=zh", "zh-TW", "zh"},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest("GET", "/api/sing"+tc.query, nil)
		c.Request.Header.Set("Accept-Language", tc.header)
		assert.Equal(t, tc.want, singLang(c), tc)
	}
}

type singEnv struct {
	r   *gin.Engine
	ids []int64
}

func newSingEnv(t *testing.T, rdb *redis.Client) (*singEnv, func(q string, args ...any) int) {
	db := pkg.NewTestPG(t)
	e := &singEnv{r: gin.New()}
	for i, s := range [][2]string{{"아주 NICE", "세븐틴"}, {"울고 싶지 않아", "세븐틴"}, {"봄날", "방탄소년단"}, {"</script><b>x", "세븐틴"}} {
		e.ids = append(e.ids, addNamedSong(t, db, s[0], s[1], 1000+i, 100-i))
	}
	_, err := db.Exec(`insert into song_foreign_name (song_info_id, name_en, name_roman, artist_en) values
		($1,'Very Nice','aju NICE','SEVENTEEN'), ($2,'','ulgo sipji ana','SEVENTEEN'), ($3,'Spring Day','bomnal','BTS')`, e.ids[0], e.ids[1], e.ids[2])
	require.NoError(t, err)
	at := func() time.Time { return time.Date(2026, 12, 25, 15, 30, 0, 0, time.UTC) } // 한국은 26일
	SingRoutes(e.r, db, rdb, at)
	return e, func(q string, args ...any) int { return countRows(t, db, q, args...) }
}

func (e *singEnv) call(method, path, body, ua string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("User-Agent", ua)
	e.r.ServeHTTP(rec, req)
	return rec
}

func TestSingPages(t *testing.T) {
	e, _ := newSingEnv(t, pkg.NewTestRedis(t))
	home := e.call("GET", "/api/sing", "", "").Body.String()
	assert.Contains(t, home, "Sing in Korea")
	assert.Contains(t, home, "Spring Day")
	assert.NotContains(t, home, "noindex")
	assert.NotContains(t, home, "/api/sing/a/seventeen", "10곡이 안 되는 가수는 단추가 없다")

	rec := e.call("GET", "/api/sing/a/SEVENTEEN?lang=th", "", "")
	page := rec.Body.String()
	assert.Equal(t, 200, rec.Code)
	assert.Empty(t, rec.Result().Cookies())
	assert.Contains(t, page, `<html lang="th">`)
	assert.Contains(t, page, `<link rel="canonical" href="https://example.com/api/sing/a/seventeen?lang=th">`, "언어마다 따로 검색에 나온다")
	assert.Contains(t, page, `<link rel="alternate" hreflang="vi" href="https://example.com/api/sing/a/seventeen?lang=vi">`)
	assert.Contains(t, page, `<link rel="alternate" hreflang="x-default" href="https://example.com/api/sing/a/seventeen">`)
	korean := e.call("GET", "/api/sing/a/"+url.PathEscape("세븐틴"), "", "")
	assert.Equal(t, 200, korean.Code, "한글 이름으로 와도 같은 가수")
	assert.Contains(t, korean.Body.String(), `<link rel="canonical" href="https://example.com/api/sing/a/seventeen">`)
	for _, want := range []string{"Very Nice", "아주 NICE (aju NICE)", "1000", "ulgo sipji ana", "울고 싶지 않아", "SEVENTEEN"} {
		assert.Contains(t, page, want)
	}
	assert.Contains(t, page, `<meta name="description" content="Very Nice 1000, ulgo sipji ana 1001,`, "검색 결과에 가수마다 다른 설명이 나온다")
	assert.NotContains(t, page, "Spring Day")
	assert.NotContains(t, page, "<b>x")
	assert.NotContains(t, page, "</script><b>")

	rec = e.call("GET", "/api/sing/a/nobody", "", "")
	assert.Equal(t, 404, rec.Code)
	assert.Contains(t, rec.Body.String(), "have a page for this artist yet")
	assert.Contains(t, rec.Body.String(), `href="/api/sing"`)
}

func TestSingSetlist(t *testing.T) {
	e, _ := newSingEnv(t, pkg.NewTestRedis(t))
	page := e.call("GET", fmt.Sprintf("/api/sing/s/%d-%d", e.ids[1], e.ids[0]), "", "").Body.String()
	assert.Contains(t, page, "MY SEVENTEEN SETLIST")
	assert.Contains(t, page, `<meta property="og:description" content="ulgo sipji ana, Very Nice">`)
	assert.Contains(t, page, fmt.Sprintf(`<meta property="og:url" content="https://example.com/api/sing/s/%d-%d">`, e.ids[1], e.ids[0]), "링크 미리보기가 canonical을 따라 가수 페이지로 가지 않게")
	assert.Contains(t, page, `<link rel="canonical" href="https://example.com/api/sing/a/seventeen">`)
	assert.NotContains(t, page, "hreflang")
	assert.Less(t, strings.Index(page, "ulgo sipji ana</b>"), strings.Index(page, "Very Nice</b>"), "고른 순서")
	assert.Contains(t, page, `/api/sing/a/seventeen`)
	assert.NotContains(t, page, "· SEVENTEEN", "한 가수면 줄마다 가수 이름을 되풀이하지 않는다")
	page = e.call("GET", fmt.Sprintf("/api/sing/s/%d-%d-999", e.ids[0], e.ids[2]), "", "").Body.String()
	assert.Contains(t, page, "MY K-POP SETLIST")
	assert.Contains(t, page, "· SEVENTEEN")

	for _, bad := range []string{"999", "abc", "1-2-3-4-5-6", "1--2", "99999999999999999999", "-1", "1%00"} {
		rec := e.call("GET", "/api/sing/s/"+bad, "", "")
		assert.Equal(t, http.StatusFound, rec.Code, bad)
		assert.Equal(t, "/api/sing", rec.Header().Get("Location"), bad)
	}
}

func TestSingFindAndCount(t *testing.T) {
	e, count := newSingEnv(t, pkg.NewTestRedis(t))
	body := e.call("POST", "/api/sing/songs", `{"q":"very nice"}`, "").Body.String()
	assert.Contains(t, body, `"titles":[{`)
	assert.Contains(t, body, `"artists":[]`)
	assert.Contains(t, body, `"title":"Very Nice"`)
	assert.Contains(t, body, `"slug":"seventeen"`)
	assert.Equal(t, 400, e.call("POST", "/api/sing/songs", `{"q":"`+strings.Repeat("a", 51)+`"}`, "").Code)
	assert.Contains(t, e.call("POST", "/api/sing/songs", `{"q":" \u0000 "}`, "").Body.String(), `"titles":[],"artists":[]`)

	for range 2 {
		assert.Equal(t, 204, e.call("POST", "/api/sing/count", `{"event":"card","lang":"th"}`, "Mozilla").Code)
	}
	assert.Equal(t, 204, e.call("POST", "/api/sing/count", `{"event":"card","lang":"th"}`, "Googlebot/2.1").Code)
	assert.Equal(t, 1, count("sing_web_count"))
	assert.Equal(t, 1, count("sing_web_count where day = '2026-12-26' and lang = 'th' and event = 'card' and n = 2"))
	assert.Equal(t, 204, e.call("POST", "/api/sing/count", `{"event":"card","lang":"zh-TW"}`, "Mozilla").Code)
	assert.Equal(t, 1, count("sing_web_count where lang = 'zh-TW' and n = 1"))
	assert.Equal(t, 400, e.call("POST", "/api/sing/count", `{"event":"x","lang":"th"}`, "").Code)
	assert.Equal(t, 400, e.call("POST", "/api/sing/count", `{"event":"card","lang":"ko"}`, "").Code)

	codes := map[int]int{}
	for range singPerMinute + 5 {
		codes[e.call("POST", "/api/sing/count", `{"event":"home","lang":"en"}`, "").Code]++
	}
	assert.Positive(t, codes[429])
}

// 구글에 알려주는 주소는 첫 화면, 이용법, 첫 화면에 단추가 있는 가수뿐이고 언어마다 하나씩 있다.
func TestSingSitemap(t *testing.T) {
	db := pkg.NewTestPG(t)
	for i := range singArtistMin {
		addNamedSong(t, db, fmt.Sprintf("group song %d", i), "GROUP", 2000+i, 0)
	}
	addNamedSong(t, db, "one song", "SMALL", 3000, 100)
	e := &singEnv{r: gin.New()}
	SingRoutes(e.r, db, pkg.NewTestRedis(t), time.Now)
	rec := e.call("GET", "/api/sitemap.xml", "", "")
	assert.Equal(t, 200, rec.Code)
	assert.Contains(t, rec.Header().Get("Content-Type"), "application/xml")
	var got struct {
		XMLName xml.Name `xml:"http://www.sitemaps.org/schemas/sitemap/0.9 urlset"`
		Locs    []string `xml:"url>loc"`
	}
	require.NoError(t, xml.Unmarshal(rec.Body.Bytes(), &got))
	assert.Len(t, got.Locs, 3*(1+len(singLangs)))
	for _, want := range []string{"/api/sing", "/api/sing?lang=zh-TW", "/api/sing/guide", "/api/sing/guide?lang=ja", "/api/sing/a/group", "/api/sing/a/group?lang=en"} {
		assert.Contains(t, got.Locs, "https://example.com"+want)
	}
	for _, loc := range got.Locs { // 목록에 있는 주소는 모두 열리고 자기 자신을 대표 주소로 적는다
		page := e.call("GET", strings.TrimPrefix(loc, "https://example.com"), "", "")
		assert.Equal(t, 200, page.Code, loc)
		assert.Contains(t, page.Body.String(), `<link rel="canonical" href="`+loc+`">`)
	}
}

// 줄 전체가 번호를 여는 단추이고 카드에 담는 단추는 따로 있다. 첫 화면은 찾기 칸 바로 아래에 이용법이 온다.
func TestSingFindFirst(t *testing.T) {
	e, _ := newSingEnv(t, pkg.NewTestRedis(t))
	home := e.call("GET", "/api/sing?lang=en", "", "").Body.String()
	artist := e.call("GET", "/api/sing/a/seventeen?lang=en", "", "").Body.String()
	at := func(want string) int {
		t.Helper()
		require.Contains(t, home, want)
		return strings.Index(home, want)
	}
	assert.Less(t, at(`id="q"`), at(singText["en"]["howLine"]))
	assert.Less(t, at(singText["en"]["howLine"]), at(`id="songs"`))
	assert.Contains(t, home, `<span class="no">1000</span></button><button class="add"`)
	assert.Contains(t, artist, `placeholder="Search SEVENTEEN songs"`)
	assert.Contains(t, artist, `<span class="no">1000</span></button><button class="add"`)
	list := e.call("GET", fmt.Sprintf("/api/sing/s/%d", e.ids[0]), "", "").Body.String()
	assert.Contains(t, list, `<span class="no">1000</span></button></li>`, "세트리스트에는 담는 단추가 없다")
}

func TestSingGuide(t *testing.T) {
	e, count := newSingEnv(t, pkg.NewTestRedis(t))
	page := e.call("GET", "/api/sing/guide?lang=ja", "", "").Body.String()
	assert.Contains(t, page, "<title>"+singText["ja"]["guideTitle"]+"</title>")
	assert.Contains(t, page, `<meta name="description" content="`+singText["ja"]["guideLead"]+`">`)
	assert.Contains(t, page, "우선예약")
	assert.Contains(t, page, `href="/api/sing?lang=ja"`)
	assert.NotContains(t, page, `href="/api/sing/guide?lang=ja">`+singText["ja"]["guideLink"], "자기 자신으로 가는 단추는 없다")
	assert.Contains(t, e.call("GET", "/api/sing", "", "").Body.String(), `href="/api/sing/guide"`)
	assert.Equal(t, 204, e.call("POST", "/api/sing/count", `{"event":"guide","lang":"ja"}`, "Mozilla").Code)
	assert.Equal(t, 1, count("sing_web_count where event = 'guide'"))
}

func TestSingRedisDown(t *testing.T) {
	e, _ := newSingEnv(t, deadRedis(t))
	assert.Equal(t, 200, e.call("GET", "/api/sing", "", "").Code)
	assert.Equal(t, 200, e.call("POST", "/api/sing/songs", `{"q":"nice"}`, "").Code)
}

// 대표곡을 넣기 전에는 지금 그대로이고, 넣으면 중국어 칸이 더해지며 고른 순서로 보인다.
func TestSingHomeTabs(t *testing.T) {
	db := pkg.NewTestPG(t)
	ids := map[string]int64{}
	for i, s := range []struct{ name, country string }{{"k1", "KOR"}, {"k2", "KOR"}, {"e1", "ENG"}, {"j1", "JPN"}, {"c1", ""}, {"c2", ""}} {
		ids[s.name] = addNamedSong(t, db, "song "+s.name, "singer "+s.name, 1000+i, 100-i)
		_, err := db.Exec(`update song_info set country = nullif($2, '') where song_info_id = $1`, ids[s.name], s.country)
		require.NoError(t, err)
	}
	for i := range singArtistMin { // 가수 단추가 하나 나오게
		addNamedSong(t, db, fmt.Sprintf("group song %d", i), "GROUP", 2000+i, 0)
	}
	e := &singEnv{r: gin.New()}
	SingRoutes(e.r, db, pkg.NewTestRedis(t), time.Now)
	chips := regexp.MustCompile(`<a href="(/api/sing\?c=[^"]+)"( aria-current="true")?>([^<]+)</a>`)
	open := func(query string) (tabs []string, on, body string) {
		rec := e.call("GET", "/api/sing"+query, "", "")
		require.Equal(t, 200, rec.Code, query)
		for _, m := range chips.FindAllStringSubmatch(rec.Body.String(), -1) {
			tabs = append(tabs, m[3])
			if m[2] != "" {
				on += m[3]
			}
		}
		return tabs, on, rec.Body.String()
	}
	same := func() {
		t.Helper()
		tabs, on, body := open("")
		assert.Equal(t, []string{"K-pop", "Pop", "J-pop"}, tabs)
		assert.Equal(t, "K-pop", on)
		assert.Contains(t, body, "song k1")
		assert.NotContains(t, body, "song j1")
		assert.Less(t, strings.Index(body, "/api/sing/a/group"), strings.Index(body, "song k1"), "K-pop은 가수 단추가 먼저")
		_, _, body = open("?lang=ja")
		assert.Less(t, strings.Index(body, "song j1"), strings.Index(body, "/api/sing/a/group"), "자기 나라 노래는 가수 단추보다 위에")
		for query, want := range map[string]string{"?c=CHN": "K-pop", "?lang=zh": "K-pop", "?lang=ja": "J-pop", "?lang=ja&c=CHN": "J-pop", "?lang=ja&c=KOR": "K-pop", "?c=eng": "Pop"} {
			_, on, _ := open(query)
			assert.Equal(t, want, on, query)
		}
	}
	same()
	for i, s := range []struct{ kind, name string }{{"kpop", "k2"}, {"pop", "e1"}, {"jpop", "j1"}, {"cpop", "c2"}, {"cpop", "c1"}} {
		addStarter(t, db, s.kind, i+1, ids[s.name])
	}
	tabs, on, body := open("?c=CHN")
	assert.Equal(t, []string{"K-pop", "Pop", "J-pop", "中文歌"}, tabs)
	assert.Equal(t, "中文歌", on)
	assert.Less(t, strings.Index(body, "song c2"), strings.Index(body, "song c1"), "고른 순서")
	assert.NotContains(t, body, "song k1")
	_, _, body = open("")
	assert.Contains(t, body, "song k2")
	assert.NotContains(t, body, "song k1", "대표곡만 보인다")
	for query, want := range map[string]string{"?lang=ja": "J-pop", "?lang=zh": "中文歌", "?lang=zh-TW": "中文歌", "?lang=en": "K-pop", "?lang=vi": "K-pop", "?lang=th": "K-pop", "?lang=id": "K-pop", "?lang=zh&c=kor": "K-pop"} {
		_, on, _ := open(query)
		assert.Equal(t, want, on, query)
	}
	_, err := db.Exec(`drop table starter_song`)
	require.NoError(t, err)
	same()
}
