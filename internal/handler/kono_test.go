package handler

import (
	"SingSong-Server/internal/pkg"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gin-gonic/gin"
	"net/http"
	"strconv"
	"testing"

	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func addKono(t *testing.T, db *sql.DB, name string, lat, lng float64, open, nameCoin bool) int64 {
	t.Helper()
	var id int64
	require.NoError(t, db.QueryRow(`insert into kono (source_key, name, lat, lng, open, name_coin) values (gen_random_uuid()::text,$1,$2,$3,$4,$5) returning kono_id`,
		name, lat, lng, open, nameCoin).Scan(&id))
	return id
}

// rate inserts a rating; cols are kono_rating columns (e.g. {"is_coin": true}); ago is an interval like "1 day".
func rate(t *testing.T, db *sql.DB, member, kono int64, cols map[string]any, ago string) {
	t.Helper()
	names, marks, args := "member_id, kono_id, updated_at", "$1, $2, now() - $3::interval", []any{member, kono, ago}
	for k, v := range cols {
		args = append(args, v)
		names += ", " + k
		marks += fmt.Sprintf(", $%d", len(args))
	}
	_, err := db.Exec(`insert into kono_rating (`+names+`) values (`+marks+`)`, args...)
	require.NoError(t, err)
}

func konoList(t *testing.T, db *sql.DB, query string) (int, KonoListResponse) {
	t.Helper()
	c, rec := pkg.NewTestGinContext("GET", "/konos?"+query, "")
	KonoList(db)(c)
	var out struct{ Data KonoListResponse }
	if rec.Code == http.StatusOK {
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
		require.NotNil(t, out.Data.Konos, "konos must be [] not null")
	}
	return rec.Code, out.Data
}

const box = "minLat=37&maxLat=38&minLng=127&maxLng=128"

func TestKonoListInBox(t *testing.T) {
	db := pkg.NewTestPG(t)
	a := addKono(t, db, "a", 37.5, 127.5, true, false)
	b := addKono(t, db, "b", 37.6, 127.6, true, false)
	addKono(t, db, "out", 40, 127.5, true, false)
	addKono(t, db, "closed", 37.5, 127.5, false, false)
	rate(t, db, addProviderMember(t, db, "kakao"), b, map[string]any{"mic": 3}, "1 day")

	code, out := konoList(t, db, box)
	require.Equal(t, http.StatusOK, code)
	require.Len(t, out.Konos, 2)
	assert.Equal(t, a, out.Konos[0].KonoID)
	assert.False(t, out.Konos[0].Rated)
	assert.True(t, out.Konos[1].Rated)
	assert.False(t, out.Truncated)
}

func TestKonoListCoinFilter(t *testing.T) {
	db := pkg.NewTestPG(t)
	m1, m2 := addProviderMember(t, db, "kakao"), addProviderMember(t, db, "kakao")
	nameOnly := addKono(t, db, "nameOnly", 37.5, 127.5, true, true)
	votedYes := addKono(t, db, "votedYes", 37.5, 127.5, true, false)
	votedNo := addKono(t, db, "votedNo", 37.5, 127.5, true, true)
	oneVote := addKono(t, db, "oneVote", 37.5, 127.5, true, false)
	for _, m := range []int64{m1, m2} {
		rate(t, db, m, votedYes, map[string]any{"is_coin": true}, "1 day")
		rate(t, db, m, votedNo, map[string]any{"is_coin": false}, "1 day")
	}
	rate(t, db, m1, oneVote, map[string]any{"is_coin": true}, "1 day")

	_, out := konoList(t, db, box+"&coin=true")
	var ids []int64
	for _, k := range out.Konos {
		ids = append(ids, k.KonoID)
	}
	assert.Equal(t, []int64{nameOnly, votedYes}, ids)

	_, all := konoList(t, db, box)
	require.Len(t, all.Konos, 4)
	require.NotNil(t, all.Konos[2].Coin)
	assert.False(t, *all.Konos[2].Coin) // votedNo
	assert.Nil(t, all.Konos[3].Coin)    // oneVote
}

func TestKonoListSampleRatingNotRated(t *testing.T) {
	db := pkg.NewTestPG(t)
	k := addKono(t, db, "k", 37.5, 127.5, true, false)
	rate(t, db, addProviderMember(t, db, "SAMPLE"), k, map[string]any{"mic": 3}, "1 day")
	_, out := konoList(t, db, box)
	require.Len(t, out.Konos, 1)
	assert.False(t, out.Konos[0].Rated)
}

func TestKonoListTruncated(t *testing.T) {
	db := pkg.NewTestPG(t)
	_, err := db.Exec(`insert into kono (source_key, name, lat, lng) select 'k' || g, 'n', 37.5, 127.5 from generate_series(1, 501) g`)
	require.NoError(t, err)
	_, out := konoList(t, db, box)
	assert.Len(t, out.Konos, konoMaxList)
	assert.True(t, out.Truncated)
}

func TestKonoListBadBox(t *testing.T) {
	db := pkg.NewTestPG(t)
	for _, q := range []string{
		"minLat=37&maxLat=38&minLng=127",
		"minLat=39&maxLat=38&minLng=127&maxLng=128",
		"minLat=x&maxLat=38&minLng=127&maxLng=128",
	} {
		code, _ := konoList(t, db, q)
		assert.Equal(t, http.StatusBadRequest, code, q)
	}
}

func konoDetail(t *testing.T, db *sql.DB, id string, lookup PlaceLookup) (int, map[string]any) {
	t.Helper()
	return konoDetailWith(t, db, pkg.NewTestRedis(t), id, lookup)
}

func konoDetailWith(t *testing.T, db *sql.DB, rdb *redis.Client, id string, lookup PlaceLookup) (int, map[string]any) {
	t.Helper()
	c, rec := pkg.NewTestGinContext("GET", "/konos/"+id, "")
	c.Params = gin.Params{{Key: "konoId", Value: id}}
	KonoDetail(db, rdb, lookup)(c)
	var out struct{ Data map[string]any }
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out.Data
}

func fakeLookup(phone, url string, err error) PlaceLookup {
	return func(context.Context, string, float64, float64) (string, string, error) { return phone, url, err }
}

func TestKonoDetailSummary(t *testing.T) {
	db := pkg.NewTestPG(t)
	k := addKono(t, db, "k", 37.5, 127.5, true, true)
	m1, m2, m3 := addProviderMember(t, db, "kakao"), addProviderMember(t, db, "kakao"), addProviderMember(t, db, "kakao")
	rate(t, db, m1, k, map[string]any{"mic": 3, "machine": "TJ"}, "1 day")
	rate(t, db, m2, k, map[string]any{"mic": 1, "machine": "TJ"}, "1 day")
	rate(t, db, m3, k, map[string]any{"mic": 3, "machine": "KY"}, "181 days")
	rate(t, db, addProviderMember(t, db, "SAMPLE"), k, map[string]any{"mic": 3, "machine": "KY"}, "1 day")

	code, d := konoDetail(t, db, strconv.FormatInt(k, 10), fakeLookup("02-1", "http://u", nil))
	require.Equal(t, http.StatusOK, code)
	assert.Equal(t, "k", d["name"])
	assert.EqualValues(t, 2, d["raters"])
	assert.Equal(t, "TJ", d["machine"])
	assert.Equal(t, "02-1", d["phone"])
	assert.Equal(t, "http://u", d["placeUrl"])
	assert.Equal(t, true, d["coin"]) // name_coin, votes < 2
	r := d["ratings"].(map[string]any)
	assert.Equal(t, map[string]any{"avg": 2.0, "count": 2.0}, r["mic"])
	assert.Equal(t, map[string]any{"avg": nil, "count": 0.0}, r["echo"])
}

func TestKonoDetailMachineTieNull(t *testing.T) {
	db := pkg.NewTestPG(t)
	k := addKono(t, db, "k", 37.5, 127.5, true, false)
	rate(t, db, addProviderMember(t, db, "kakao"), k, map[string]any{"machine": "TJ"}, "1 day")
	rate(t, db, addProviderMember(t, db, "kakao"), k, map[string]any{"machine": "KY"}, "1 day")
	_, d := konoDetail(t, db, strconv.FormatInt(k, 10), fakeLookup("", "", nil))
	assert.Nil(t, d["machine"])
	assert.Nil(t, d["phone"]) // empty from Kakao -> null
	assert.Nil(t, d["placeUrl"])
}

// 천 원에 몇 곡: 많이 나온 답, 같으면 최근 답. 0(시간제)도 답이다.
func TestKonoDetailSongsPer1000(t *testing.T) {
	db := pkg.NewTestPG(t)
	price := func(k int64) any {
		code, d := konoDetail(t, db, strconv.FormatInt(k, 10), fakeLookup("", "", nil))
		require.Equal(t, http.StatusOK, code)
		require.Contains(t, d, "songsPer1000")
		return d["songsPer1000"]
	}
	k := addKono(t, db, "k", 37.5, 127.5, true, true)
	add := func(provider string, n int, ago string) {
		rate(t, db, addProviderMember(t, db, provider), k, map[string]any{"songs_per_1000": n}, ago)
	}
	assert.Nil(t, price(k))
	add("kakao", 4, "181 days")
	add("SAMPLE", 4, "1 day")
	assert.Nil(t, price(k))
	add("kakao", 3, "5 days")
	add("kakao", 0, "2 days")
	assert.EqualValues(t, 0, price(k))
	add("kakao", 3, "9 days")
	assert.EqualValues(t, 3, price(k))
}

func TestKonoRateSongsPer1000(t *testing.T) {
	db := pkg.NewTestPG(t)
	k := strconv.FormatInt(addKono(t, db, "k", 37.5, 127.5, true, false), 10)
	m := addProviderMember(t, db, "Kakao")
	get := func() (n sql.NullInt64) {
		require.NoError(t, db.QueryRow(`select songs_per_1000 from kono_rating where member_id=$1`, m).Scan(&n))
		return
	}
	assert.Equal(t, http.StatusOK, konoRate(t, db, m, k, `{"songsPer1000":3}`))
	assert.Equal(t, http.StatusOK, konoRate(t, db, m, k, `{"mic":2}`))
	assert.Equal(t, sql.NullInt64{Int64: 3, Valid: true}, get())
	assert.Equal(t, http.StatusOK, konoRate(t, db, m, k, `{"songsPer1000":0}`))
	assert.Equal(t, sql.NullInt64{Int64: 0, Valid: true}, get())
}

func TestKonoDetailLookupFails(t *testing.T) {
	db := pkg.NewTestPG(t)
	k := addKono(t, db, "k", 37.5, 127.5, true, false)
	code, d := konoDetail(t, db, strconv.FormatInt(k, 10), fakeLookup("", "", errors.New("down")))
	require.Equal(t, http.StatusOK, code)
	assert.Nil(t, d["phone"])
	assert.Nil(t, d["placeUrl"])
}

func TestKonoDetailNotFound(t *testing.T) {
	db := pkg.NewTestPG(t)
	closed := addKono(t, db, "c", 37.5, 127.5, false, false)
	for _, id := range []string{"999999", strconv.FormatInt(closed, 10)} {
		code, _ := konoDetail(t, db, id, fakeLookup("", "", nil))
		assert.Equal(t, http.StatusNotFound, code, id)
	}
	code, _ := konoDetail(t, db, "abc", fakeLookup("", "", nil))
	assert.Equal(t, http.StatusBadRequest, code)
}

func TestKonoDetailNoStore(t *testing.T) {
	db := pkg.NewTestPG(t)
	cols := func() string {
		var s string
		require.NoError(t, db.QueryRow(`select string_agg(column_name, ',' order by column_name) from information_schema.columns where table_schema = current_schema() and table_name = 'kono'`).Scan(&s))
		return s
	}
	k := addKono(t, db, "k", 37.5, 127.5, true, false)
	konoDetail(t, db, strconv.FormatInt(k, 10), fakeLookup("02-1", "http://u", nil))
	assert.Equal(t, "address,kono_id,lat,lng,name,name_coin,open,source_key,updated_at", cols())
}

func konoRate(t *testing.T, db *sql.DB, member int64, id, body string) int {
	t.Helper()
	c, rec := pkg.NewTestGinContext("PUT", "/konos/"+id+"/rating", body)
	c.Params = gin.Params{{Key: "konoId", Value: id}}
	c.Set("memberId", member)
	KonoRate(db)(c)
	return rec.Code
}

func TestKonoRateGuest403(t *testing.T) {
	db := pkg.NewTestPG(t)
	k := addKono(t, db, "k", 37.5, 127.5, true, false)
	g := addProviderMember(t, db, "Anonymous")
	assert.Equal(t, http.StatusForbidden, konoRate(t, db, g, strconv.FormatInt(k, 10), `{"mic":3}`))
	var n int
	require.NoError(t, db.QueryRow(`select count(*) from kono_rating`).Scan(&n))
	assert.Zero(t, n)
}

func TestKonoRatePartialOverwrite(t *testing.T) {
	db := pkg.NewTestPG(t)
	k := strconv.FormatInt(addKono(t, db, "k", 37.5, 127.5, true, false), 10)
	m := addProviderMember(t, db, "Kakao")
	get := func() (mic, echo sql.NullInt64, at string) {
		require.NoError(t, db.QueryRow(`select mic, echo, updated_at::text from kono_rating where member_id=$1`, m).Scan(&mic, &echo, &at))
		return
	}
	assert.Equal(t, http.StatusOK, konoRate(t, db, m, k, `{"mic":3}`))
	_, err := db.Exec(`update kono_rating set updated_at = now() - interval '1 day'`)
	require.NoError(t, err)
	_, _, before := get()
	assert.Equal(t, http.StatusOK, konoRate(t, db, m, k, `{"echo":1,"machine":"TJ","isCoin":true}`))
	mic, echo, after := get()
	assert.Equal(t, int64(3), mic.Int64)
	assert.Equal(t, int64(1), echo.Int64)
	assert.NotEqual(t, before, after)
	assert.Equal(t, http.StatusOK, konoRate(t, db, m, k, `{"mic":1}`))
	mic, echo, _ = get()
	assert.Equal(t, int64(1), mic.Int64)
	assert.Equal(t, int64(1), echo.Int64)
	var n int
	require.NoError(t, db.QueryRow(`select count(*) from kono_rating`).Scan(&n))
	assert.Equal(t, 1, n)
}

func TestKonoRateValidation(t *testing.T) {
	db := pkg.NewTestPG(t)
	k := strconv.FormatInt(addKono(t, db, "k", 37.5, 127.5, true, false), 10)
	m := addProviderMember(t, db, "Kakao")
	for _, body := range []string{`{}`, `{"mic":4}`, `{"wait":0}`, `{"machine":"X"}`, `{"songsPer1000":-1}`, `{"songsPer1000":5}`, `{bad`} {
		assert.Equal(t, http.StatusBadRequest, konoRate(t, db, m, k, body), body)
	}
	assert.Equal(t, http.StatusBadRequest, konoRate(t, db, m, "abc", `{"mic":1}`))
}

func TestKonoRateClosedOr404(t *testing.T) {
	db := pkg.NewTestPG(t)
	closed := addKono(t, db, "c", 37.5, 127.5, false, false)
	m := addProviderMember(t, db, "Kakao")
	for _, id := range []string{"999999", strconv.FormatInt(closed, 10)} {
		assert.Equal(t, http.StatusNotFound, konoRate(t, db, m, id, `{"mic":2}`), id)
	}
}

func konoMine(t *testing.T, db *sql.DB, member int64, id string) (int, bool) {
	t.Helper()
	c, rec := pkg.NewTestGinContext("GET", "/konos/"+id+"/rating", "")
	c.Params = gin.Params{{Key: "konoId", Value: id}}
	c.Set("memberId", member)
	KonoMyRating(db)(c)
	var out struct{ Data struct{ Rated bool } }
	if rec.Code == http.StatusOK {
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
	}
	return rec.Code, out.Data.Rated
}

// 홈 평가 카드는 내가 한 번이라도 평가한 코노면 다시 묻지 않는다. 180일 지난 평가도 센다.
func TestKonoMyRating(t *testing.T) {
	db := pkg.NewTestPG(t)
	me, other := addProviderMember(t, db, "kakao"), addProviderMember(t, db, "kakao")
	mine := addKono(t, db, "mine", 37.5, 127.5, true, false)
	old := addKono(t, db, "old", 37.5, 127.5, true, false)
	others := addKono(t, db, "others", 37.5, 127.5, true, false)
	rate(t, db, me, mine, map[string]any{"mic": 3}, "1 day")
	rate(t, db, me, old, map[string]any{"mic": 3}, "400 days")
	rate(t, db, other, others, map[string]any{"mic": 3}, "1 day")

	for _, tc := range []struct {
		kono int64
		want bool
	}{{mine, true}, {old, true}, {others, false}} {
		code, rated := konoMine(t, db, me, strconv.FormatInt(tc.kono, 10))
		require.Equal(t, http.StatusOK, code)
		assert.Equal(t, tc.want, rated, "kono %d", tc.kono)
	}
	code, _ := konoMine(t, db, me, "abc")
	assert.Equal(t, http.StatusBadRequest, code)
}
