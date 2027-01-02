package handler

import (
	"SingSong-Server/internal/pkg"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNearDistance(t *testing.T) {
	for _, tc := range []struct {
		typed, name string
		want        int // -1은 다른 이름
	}{
		{"둰은비", "권은비", 1},
		{"더 크로수", "더 크로스", 1},
		{"무단침임", "무단침입(Trespass)", 1}, // 괄호 앞만으로도 견준다
		{"떠나가요떠나지마요", "떠나가요, 떠나지마요", 0},
		{"Happy chrismas", "Happy Christmas", 1},
		{"frinds", "Friends", 1},
		{"n1a4", "B1A4", 1},
		{"beyonce", "Beyoncé", 0},
		{"일본어", "일년", -1},
		{"rap team", "TEAM", -1},
		{"Hor", "Her", -1}, // 짧으면 한 글자만 달라도 다른 말이다
		{"!!!", "ME!", -1},
	} {
		got := -1
		if typed := nearKey(tc.typed); nearMax(typed) > 0 {
			got = nearDistance(typed, nearNames(tc.name), nearMax(typed))
		}
		assert.Equal(t, tc.want, got, "%s ~ %s", tc.typed, tc.name)
	}
}

func TestSearchNear(t *testing.T) {
	db := pkg.NewTestPG(t)
	gin.SetMode(gin.TestMode)
	addSearchSong(t, db, "Door", "권은비", 1, 100, false, false)
	addSearchSong(t, db, "Underwater", "권은비", 2, 900, false, false)
	addSearchSong(t, db, "Glitch", "권은비", 3, 9000, true, false)
	addSearchSong(t, db, "떠나가요, 떠나지마요", "먼데이 키즈", 4, 10, false, false)
	addSearchSong(t, db, "Show", "김원준", 5, 10, false, false)
	addSearchSong(t, db, "내 여자친구를 부탁해", "박지헌&강민경", 6, 10, false, false)
	addSearchSong(t, db, "봄날", "방탄소년단", 7, 10, false, false)
	addForeignName(t, db, 7, "Spring Day", "bomnal", "BTS")
	addSearchSong(t, db, "손님", "다른 가수,권은비", 8, 10, false, false)

	addSearchSong(t, db, "크다 그리고 더", "누군가", 9, 10, false, false)
	addSearchSong(t, db, "Don't Cry", "더 크로스", 10, 10, false, false)

	r := gin.New()
	r.Use(func(c *gin.Context) { c.Set("memberId", int64(1)) })
	r.GET("/s/:searchKeyword", SearchSongsV2(db))
	r.GET("/artist", SearchSongsByAristV2(db))
	r.GET("/name", SearchSongsBySongNameV2(db))
	get := func(path string) map[string]json.RawMessage {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var body struct{ Data map[string]json.RawMessage }
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
		return body.Data
	}
	numbers := func(raw json.RawMessage) []int {
		var songs []SongSearchInfoV2Response
		require.NoError(t, json.Unmarshal(raw, &songs))
		got := []int{}
		for _, s := range songs {
			got = append(got, s.SongNumber)
		}
		return got
	}

	for _, tc := range []struct {
		kw            string
		names, artist []int
		near          bool
	}{
		{"둰은비", []int{}, []int{2, 1, 8, 3}, true}, // 인기순, 반주 녹음은 뒤
		{"떠나가요 떠나지마요", []int{4}, []int{}, false},
		{"떠나가요떠나지마요", []int{4}, []int{}, true},
		{"Show 김원준", []int{5}, []int{}, false},
		{"강민경 박지헌", []int{}, []int{6}, false},
		{"더 크", []int{}, []int{10}, false}, // 쓰다 만 한 글자 낱말들은 제목과 가수로 나누지 않는다
		{"Sprng Day", []int{7}, []int{}, true},
		{"권은비", []int{}, []int{2, 1, 8, 3}, false},
		{"전혀 없는 노래", []int{}, []int{}, false},
	} {
		d := get("/s/" + url.PathEscape(tc.kw))
		assert.Equal(t, tc.names, numbers(d["songName"]), tc.kw)
		assert.ElementsMatch(t, tc.artist, numbers(d["artistName"]), tc.kw)
		_, near := d["near"] // 옛 앱은 모든 칸의 길이를 세므로 아닐 때는 칸이 없어야 한다
		assert.Equal(t, tc.near, near, tc.kw)
	}
	assert.Equal(t, []int{2, 1, 8, 3}, numbers(get("/s/" + url.PathEscape("둰은비"))["artistName"]))

	typo := url.QueryEscape("둰은비")
	assert.Equal(t, []int{2, 1, 8, 3}, numbers(get("/artist?keyword=" + typo)["songs"]))
	assert.Empty(t, numbers(get("/artist?page=2&keyword=" + typo)["songs"]))
	assert.Empty(t, numbers(get("/name?keyword=" + typo)["songs"]))
	assert.Equal(t, []int{5}, numbers(get("/name?keyword=" + url.QueryEscape("Show 김원준"))["songs"]))

	_, _, err := searchNear(context.Background(), db, "둰은비", 2)
	require.NoError(t, err)
}
