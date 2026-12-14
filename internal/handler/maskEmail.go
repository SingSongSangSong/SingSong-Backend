package handler

import "regexp"

var emailPattern = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}`)

// 댓글·글은 모두에게 보이므로 이메일 주소는 저장할 때 가린다(2026-12-14, 홈 댓글 띠에 이메일이 노출됨).
func maskEmails(s string) string {
	return emailPattern.ReplaceAllString(s, "***")
}
