package handler

import (
	"SingSong-Server/internal/pkg"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var pickSeq int

// addPickSong inserts a song with the columns pick filters/sorts on.
func addPickSong(t *testing.T, db *sql.DB, genre, gender string, tj, pop float64, likes int) int64 {
	t.Helper()
	pickSeq++
	var id int64
	require.NoError(t, db.QueryRow(`insert into song_info (song_name, artist_name, artist_gender, genre, tj_score, popularity, melon_likes, song_number)
		values ($1,'가수',$2,$3,$4,$5,$6,$7) returning song_info_id`, fmt.Sprintf("뽑기%d", pickSeq), gender, genre, tj, pop, likes, 500000+pickSeq).Scan(&id))
	return id
}

func callPick(t *testing.T, db *sql.DB, memberID int64, query string) (int, []map[string]any) {
	t.Helper()
	c, rec := pkg.NewTestGinContext("GET", "/pick?"+query, "")
	c.Set("memberId", memberID)
	Pick(db)(c)
	var out struct{ Data []map[string]any }
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out.Data
}

func pickIDs(list []map[string]any) []int64 {
	ids := make([]int64, len(list))
	for i, s := range list {
		ids[i] = int64(s["songId"].(float64))
	}
	return ids
}

func TestPickOrderAndLimit(t *testing.T) {
	db := pkg.NewTestPG(t)
	type row struct {
		id    int64
		score float64
		likes int
	}
	var rows []row
	for i := 0; i < 120; i++ {
		tj, pop, likes := float64(i%7), float64(i%3)/10, i%5
		rows = append(rows, row{addPickSong(t, db, "발라드", "여성", tj, pop, likes), tj + pop, likes})
	}
	sort.SliceStable(rows, func(a, b int) bool {
		if rows[a].score != rows[b].score {
			return rows[a].score > rows[b].score
		}
		return rows[a].likes > rows[b].likes // equal keys stay in id order
	})
	code, list := callPick(t, db, 0, "genre=ballad&gender=female")
	require.Equal(t, http.StatusOK, code)
	require.Len(t, list, 100)
	for i, s := range list {
		assert.Equal(t, float64(i+1), s["rank"])
		assert.Equal(t, rows[i].id, int64(s["songId"].(float64)), "rank %d", i+1)
	}
}

func TestPickGenreGender(t *testing.T) {
	db := pkg.NewTestPG(t)
	ok := addPickSong(t, db, "발라드, 국내드라마", "여성", 1, 0, 0)
	addPickSong(t, db, "발라드", "남성", 1, 0, 0)
	addPickSong(t, db, "댄스", "여성", 1, 0, 0)
	_, list := callPick(t, db, 0, "genre=ballad&gender=female")
	assert.Equal(t, []int64{ok}, pickIDs(list))

	p1 := addPickSong(t, db, "POP", "남성", 1, 0, 0)
	p2 := addPickSong(t, db, "POP, 록/메탈", "남성", 1, 0, 0)
	addPickSong(t, db, "J-POP", "남성", 1, 0, 0)
	addPickSong(t, db, "애니메이션/웹툰, J-POP", "남성", 1, 0, 0)
	_, list = callPick(t, db, 0, "genre=pop&gender=male")
	assert.ElementsMatch(t, []int64{p1, p2}, pickIDs(list))

	jp := addPickSong(t, db, "J-POP", "혼성", 1, 0, 0)
	_, list = callPick(t, db, 0, "genre=jpop&gender=any")
	assert.Contains(t, pickIDs(list), jp)

	r1 := addPickSong(t, db, "인디", "남성", 1, 0, 0)
	r2 := addPickSong(t, db, "록/메탈", "남성", 1, 0, 0)
	_, list = callPick(t, db, 0, "genre=rock&gender=male")
	assert.ElementsMatch(t, []int64{r1, r2, p2}, pickIDs(list))
}

func TestPickExcludesMRLiveDeleted(t *testing.T) {
	db := pkg.NewTestPG(t)
	ok := addPickSong(t, db, "발라드", "남성", 1, 0, 0)
	for _, set := range []string{"is_mr = true", "is_live = true", "deleted_at = now()"} {
		id := addPickSong(t, db, "발라드", "남성", 9, 0, 0)
		_, err := db.Exec(`update song_info set `+set+` where song_info_id = $1`, id)
		require.NoError(t, err)
	}
	_, list := callPick(t, db, 0, "genre=ballad&gender=male")
	assert.Equal(t, []int64{ok}, pickIDs(list))
}

func TestPickBadParams400(t *testing.T) {
	db := pkg.NewTestPG(t)
	for _, q := range []string{"gender=male", "genre=ballad", "genre=kpop&gender=male", "genre=ballad&gender=x", "genre=ballad%27--&gender=any", ""} {
		code, _ := callPick(t, db, 0, q)
		assert.Equal(t, http.StatusBadRequest, code, q)
	}
}

func TestPickSkipsUnknownForMember(t *testing.T) {
	db := pkg.NewTestPG(t)
	m := addTestMember(t, db)
	hidden := addPickSong(t, db, "발라드", "남성", 9, 0, 0)
	rest := make([]int64, 100)
	for i := range rest {
		rest[i] = addPickSong(t, db, "발라드", "남성", 1, 0, 0)
	}
	addAction(t, db, m, hidden, "UNKNOWN")

	_, list := callPick(t, db, m, "genre=ballad&gender=male")
	require.Len(t, list, 100)
	assert.NotContains(t, pickIDs(list), hidden)
	assert.Equal(t, float64(100), list[99]["rank"])

	_, list = callPick(t, db, 0, "genre=ballad&gender=male")
	assert.Equal(t, hidden, pickIDs(list)[0])
}

func TestPickEmptyArray(t *testing.T) {
	db := pkg.NewTestPG(t)
	c, rec := pkg.NewTestGinContext("GET", "/pick?genre=trot&gender=any", "")
	Pick(db)(c)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `{"message":"success","data":[]}`, rec.Body.String())
}

func TestPickDuetHighTags(t *testing.T) {
	db := pkg.NewTestPG(t)
	d := addPickSong(t, db, "발라드", "혼성", 1, 0, 0)
	h := addPickSong(t, db, "록/메탈", "남성", 1, 0, 0)
	addPickSong(t, db, "댄스", "여성", 1, 0, 0)
	_, err := db.Exec(`update song_info set duet = true where song_info_id = $1`, d)
	require.NoError(t, err)
	_, err = db.Exec(`update song_info set high = true where song_info_id = $1`, h)
	require.NoError(t, err)
	_, list := callPick(t, db, 0, "genre=duet&gender=any")
	assert.Equal(t, []int64{d}, pickIDs(list))
	_, list = callPick(t, db, 0, "genre=high&gender=male")
	assert.Equal(t, []int64{h}, pickIDs(list))
}

func TestPickKnownFirst(t *testing.T) {
	db := pkg.NewTestPG(t)
	known := map[int64]bool{}
	for i := 0; i < 30; i++ {
		known[addPickSong(t, db, "발라드", "여성", 0, 0, 10000)] = true
	}
	for i := 0; i < 30; i++ {
		addPickSong(t, db, "발라드", "여성", 100, 1, 9999) // higher TJ, under the threshold
	}
	code, list := callPick(t, db, 0, "genre=ballad&gender=female")
	require.Equal(t, http.StatusOK, code)
	require.Len(t, list, 60)
	for i, id := range pickIDs(list) {
		assert.Equal(t, i < 30, known[id], "rank %d", i+1)
	}
}

func TestPickKnownOrderVaries(t *testing.T) {
	db := pkg.NewTestPG(t)
	for i := 0; i < 150; i++ {
		addPickSong(t, db, "발라드", "여성", float64(i), 0, 20000)
	}
	_, a := callPick(t, db, 0, "genre=ballad&gender=female")
	_, b := callPick(t, db, 0, "genre=ballad&gender=female")
	assert.NotEqual(t, pickIDs(a), pickIDs(b))
}
