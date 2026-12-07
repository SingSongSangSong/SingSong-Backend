package handler

import (
	"SingSong-Server/internal/db/models"
	"testing"
	"time"

	"github.com/volatiletech/null/v8"
)

func TestSongDescriptionOnlyNewSummaries(t *testing.T) {
	seoul := time.FixedZone("KST", 9*3600)
	cases := []struct {
		name string
		s    models.SongInfo
		want string
	}{
		{"새 설명", models.SongInfo{LyricsSummary: null.StringFrom("2000년대 발라드."), TaggedAt: null.TimeFrom(time.Date(2026, 12, 8, 7, 0, 0, 0, seoul))}, "2000년대 발라드."},
		{"예전 설명은 숨김", models.SongInfo{LyricsSummary: null.StringFrom("옛 요약"), TaggedAt: null.TimeFrom(time.Date(2024, 9, 1, 0, 0, 0, 0, seoul))}, ""},
		{"태그 시각 없음", models.SongInfo{LyricsSummary: null.StringFrom("옛 요약")}, ""},
		{"설명 없음", models.SongInfo{TaggedAt: null.TimeFrom(time.Date(2026, 12, 8, 0, 0, 0, 0, seoul))}, ""},
	}
	for _, c := range cases {
		if got := songDescription(&c.s); got != c.want {
			t.Errorf("%s: %q", c.name, got)
		}
	}
}
