package handler

import (
	"SingSong-Server/internal/db/models"
	"context"
	"database/sql"
	"regexp"
	"strings"
	"unicode"

	"github.com/volatiletech/sqlboiler/v4/queries/qm"
	"golang.org/x/text/unicode/norm"
)

// nearKeyMax: 이보다 긴 글은 제목이 아니라 문장이다. 견주는 시간도 길이만큼 늘어난다.
const nearKeyMax = 90

var nearSplit = regexp.MustCompile(`[,&]`)

// nearKey는 견줄 글자들: 소문자, 부호와 빈칸 없음, 한글은 자모로 풀어 "둰"과 "권"이 한 글자만 다르다.
func nearKey(s string) []rune {
	key := []rune{}
	for _, r := range norm.NFD.String(strings.ToLower(searchFold(s))) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.Is(unicode.Mn, r) {
			key = append(key, r)
		}
	}
	return key
}

// nearMax는 봐줄 글자 차이다. 여섯 글자에 하나, 너무 짧거나 길면 0(찾지 않음).
func nearMax(key []rune) int {
	if len(key) < 4 || len(key) > nearKeyMax {
		return 0
	}
	return min(max(1, len(key)/6), 3)
}

// nearNames는 이름 전체, 괄호 앞, 함께 부른 가수 하나하나다.
func nearNames(name string) [][]rune {
	front, _, _ := strings.Cut(name, "(")
	keys := [][]rune{nearKey(name)}
	if front != name {
		keys = append(keys, nearKey(front))
	}
	if parts := nearSplit.Split(front, -1); len(parts) > 1 {
		for _, p := range parts {
			keys = append(keys, nearKey(p))
		}
	}
	return keys
}

// nearDistance는 typed와 가장 가까운 이름의 글자 차이(편집 거리)다. most보다 멀면 -1.
func nearDistance(typed []rune, names [][]rune, most int) int {
	best := -1
	for _, name := range names {
		if len(name) < len(typed)-most || len(name) > len(typed)+most || len(name) == 0 {
			continue
		}
		row := make([]int, len(name)+1)
		for j := range row {
			row[j] = j
		}
		for i, a := range typed {
			diagonal := row[0]
			row[0] = i + 1
			for j, b := range name {
				cost := diagonal
				if a != b {
					cost = 1 + min(diagonal, row[j], row[j+1])
				}
				diagonal, row[j+1] = row[j+1], cost
			}
		}
		if d := row[len(name)]; d <= most && (best < 0 || d < best) {
			best = d
		}
	}
	return best
}

// searchNear는 아무것도 못 찾은 검색어와 글자가 가장 비슷한 제목과 가수의 곡이다. 가장 가까운 것만 준다.
// shortcut: 부를 때마다 모든 이름을 읽는다. 결과 없는 검색이 초마다 오면 이름을 메모리에 둔다.
func searchNear(ctx context.Context, db *sql.DB, keyword string, limit int) (byName, byArtist models.SongInfoSlice, err error) {
	typed := nearKey(keyword)
	most := nearMax(typed)
	if most == 0 {
		return nil, nil, nil
	}
	rows, err := db.QueryContext(ctx, `select s.song_info_id, s.song_name, s.artist_name, coalesce(f.name_en, ''), coalesce(f.name_roman, ''), coalesce(f.artist_en, ''), coalesce(f.name_ko, '')
		from song_info s left join song_foreign_name f using (song_info_id)`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	var names, artists []int64
	closer := func(text ...string) bool { // 더 가까운 이름이 나오면 그때까지 찾은 것을 버린다
		hit := false
		for _, s := range text {
			if d := nearDistance(typed, nearNames(s), most); d >= 0 {
				if d < most {
					names, artists, most = nil, nil, d
				}
				hit = true
			}
		}
		return hit
	}
	for rows.Next() {
		var id int64
		var name, artist, nameEn, nameRoman, artistEn, nameKo string
		if err := rows.Scan(&id, &name, &artist, &nameEn, &nameRoman, &artistEn, &nameKo); err != nil {
			return nil, nil, err
		}
		if closer(name, nameEn, nameRoman, nameKo) {
			names = append(names, id)
		}
		if closer(artist, artistEn) {
			artists = append(artists, id)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	load := func(ids []int64) models.SongInfoSlice {
		if err != nil || len(ids) == 0 {
			return nil
		}
		var songs models.SongInfoSlice
		songs, err = models.SongInfos(
			qm.Where("song_info_id = any(?)", ids),
			qm.OrderBy("(coalesce(is_mr, false) or coalesce(is_live, false)), melon_likes desc nulls last, song_info_id"),
			qm.Limit(limit),
		).All(ctx, db)
		return songs
	}
	byName, byArtist = load(names), load(artists)
	return byName, byArtist, err
}
