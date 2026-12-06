package handler

import (
	"SingSong-Server/internal/db/models"
	"context"
	"database/sql"
	"strings"
	"unicode"

	"github.com/volatiletech/sqlboiler/v4/boil"
)

var bannedSearchWords = []string{"시발", "씨발", "씨빨", "시빨", "씨팔", "시팔", "ㅅㅂ", "ㅆㅂ", "병신", "븅신", "ㅂㅅ", "좆", "존나", "졸라", "ㅈㄴ", "개새", "개색", "개쌔", "섹스", "fuck", "shit", "bitch", "자지", "니미", "느금", "엠창", "애미", "애비", "ㅗ"}

// isBannedSearchText 한글·자모 금지어는 공백·기호를 지운 글에 들어 있는지, 영어 금지어는 낱말 앞부분이 맞는지 본다.
func isBannedSearchText(text string) bool {
	lower := strings.ToLower(text)
	stripped := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.IsPunct(r) || unicode.IsSymbol(r) {
			return -1
		}
		return r
	}, lower)
	tokens := strings.FieldsFunc(lower, func(r rune) bool { return r >= 0x80 || !(unicode.IsLetter(r) || unicode.IsDigit(r)) })
	for _, w := range bannedSearchWords {
		if w[0] < 0x80 { // 영어는 낱말 앞부분만 본다("Wish it"의 "shit"은 안 걸리고 "fucking"은 걸림)
			for _, t := range tokens {
				if strings.HasPrefix(t, w) {
					return true
				}
			}
		} else if strings.Contains(stripped, w) {
			return true
		}
	}
	return false
}

// recentSearchTexts 최근 7일, 2명 이상이 찾은 검색어를 최신순으로 size개. 금지어는 뺀다.
func recentSearchTexts(ctx context.Context, db *sql.DB, size int) ([]string, error) {
	// 100개 안에서 금지어를 거르므로 금지어가 100개 넘게 몰리면 결과가 줄 수 있다.
	rows, err := db.QueryContext(ctx, `
		select (array_agg(btrim(search_text) order by created_at desc))[1]
		from search_log
		where deleted_at is null and created_at > now() - interval '7 days' and btrim(search_text) <> ''
		group by lower(btrim(search_text))
		having count(distinct member_id) >= 2
		order by max(created_at) desc
		limit 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	texts := []string{}
	for rows.Next() && len(texts) < size {
		var s string
		if err := rows.Scan(&s); err != nil {
			return nil, err
		}
		if !isBannedSearchText(s) {
			texts = append(texts, s)
		}
	}
	return texts, rows.Err()
}

// logSearch 곡이 하나도 안 나온 검색은 기록하지 않는다.
func logSearch(ctx context.Context, db *sql.DB, memberID int64, text string, found int) error {
	if found == 0 {
		return nil
	}
	l := models.SearchLog{MemberID: memberID, SearchText: text}
	return l.Insert(ctx, db, boil.Infer())
}
