package handler

import (
	_ "embed"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// hantTable은 줄마다 번체 한 글자와 간체 한 글자다. 중국어 곡은 간체로만 저장돼 있다.
//
//go:embed hant.txt
var hantTable string

var hans = func() map[rune]rune {
	m := map[rune]rune{}
	for _, line := range strings.Split(hantTable, "\n") {
		if r := []rune(line); len(r) == 2 {
			m[r[0]] = r[1]
		}
	}
	return m
}()

// searchFold는 번체를 간체로, 악센트가 붙은 라틴 글자를 악센트 없는 글자로 바꾼다. 가나의 탁점과 한글은 그대로 둔다.
func searchFold(s string) string {
	var b strings.Builder
	latin := false
	for _, r := range s {
		if latin && unicode.Is(unicode.Mn, r) {
			continue // 글자와 악센트가 따로 온 것
		}
		if latin = unicode.Is(unicode.Latin, r); latin {
			r = []rune(norm.NFD.String(string(r)))[0]
		} else if to, ok := hans[r]; ok {
			r = to
		}
		b.WriteRune(r)
	}
	return b.String()
}
