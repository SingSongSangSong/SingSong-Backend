package handler

import (
	"SingSong-Server/internal/pkg"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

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
