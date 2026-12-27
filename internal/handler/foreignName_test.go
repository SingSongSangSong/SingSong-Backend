package handler

import (
	"SingSong-Server/internal/pkg"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 앱은 화면에 보이는 곡의 id를 보내고 이름이 있는 곡만 돌려받는다.
func TestSongForeignNames(t *testing.T) {
	db := pkg.NewTestPG(t)
	addSearchSong(t, db, "봄날", "방탄소년단", 1, 1, false, false)
	addSearchSong(t, db, "나비", "나비 가수", 2, 1, false, false)
	addSearchSong(t, db, "Love Dive", "IVE", 3, 1, false, false)
	addSearchSong(t, db, "マリーゴールド", "あいみょん", 4, 1, false, false)
	addForeignName(t, db, 1, "Spring Day", "bomnal", "BTS")
	addForeignName(t, db, 4, "Marigold", "", "Aimyon")
	addForeignName(t, db, 2, "", "nabi", "")
	id := func(number int) (id int64) {
		require.NoError(t, db.QueryRow(`select song_info_id from song_info where song_number = $1`, number).Scan(&id))
		return id
	}
	post := func(body string) (int, []map[string]any) {
		c, rec := pkg.NewTestGinContext("POST", "/songs/names", body)
		SongForeignNames(db)(c)
		var out struct{ Data []map[string]any }
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
		return rec.Code, out.Data
	}

	code, got := post(fmt.Sprintf(`{"songIds":[%d,%d,%d,%d,%d,99999]}`, id(1), id(2), id(1), id(3), id(4)))
	assert.Equal(t, http.StatusOK, code)
	assert.ElementsMatch(t, []map[string]any{
		{"songId": float64(id(1)), "nameEn": "Spring Day", "nameRoman": "bomnal", "artistEn": "BTS"},
		{"songId": float64(id(2)), "nameEn": "", "nameRoman": "nabi", "artistEn": ""},
		{"songId": float64(id(4)), "nameEn": "Marigold", "nameRoman": "", "artistEn": ""}, // 가수는 원래 글자로 보인다
	}, got)

	code, got = post(`{"songIds":[99999]}`)
	assert.Equal(t, http.StatusOK, code)
	assert.NotNil(t, got, "null이 아니라 []")
	assert.Empty(t, got)

	hundred := strings.TrimSuffix(strings.Repeat("1,", 100), ",")
	code, _ = post(`{"songIds":[` + hundred + `]}`)
	assert.Equal(t, http.StatusOK, code)
	for _, bad := range []string{`{"songIds":[]}`, `{}`, `{"songIds":[` + hundred + `,1]}`, `{"songIds":["a"]}`} {
		code, _ = post(bad)
		assert.Equal(t, http.StatusBadRequest, code)
	}
}
