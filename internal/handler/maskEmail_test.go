package handler

import "testing"

func TestMaskEmails(t *testing.T) {
	cases := map[string]string{
		"abc.def@gmail.com":            "***",
		"연락 주세요 a_b+1@naver.co.kr 감사": "연락 주세요 *** 감사",
		"두 개 x@y.com, z@w.net":         "두 개 ***, ***",
		"@멘션이나 골뱅이@ 는 그대로":            "@멘션이나 골뱅이@ 는 그대로",
		"노래 좋아요":                       "노래 좋아요",
	}
	for in, want := range cases {
		if got := maskEmails(in); got != want {
			t.Errorf("maskEmails(%q) = %q, want %q", in, got, want)
		}
	}
}
