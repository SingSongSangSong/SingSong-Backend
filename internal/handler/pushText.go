package handler

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// pushTexts: 서버 푸시 문구를 폰의 언어로. 열쇠는 한국어 문구다.
// 광고는 어느 언어든 "(광고)"로 시작하고 수신거부 방법을 적는다(정보통신망법 50조). 메뉴 이름은 앱의 번역과 같게 쓴다.
var pushTexts = map[string]map[string]string{
	"게시글에 새로운 댓글이 달렸어요!": {
		"en": "New comment on your post!", "vi": "Bài viết của bạn có bình luận mới!",
		"th": "มีความคิดเห็นใหม่ในโพสต์ของคุณ!", "id": "Ada komentar baru di postinganmu!"},
	"댓글에 새로운 답글이 달렸어요!": {
		"en": "New reply to a comment!", "vi": "Bình luận có phản hồi mới!",
		"th": "มีการตอบกลับความคิดเห็นใหม่!", "id": "Ada balasan baru di komentar!"},
	"누군가 당신의 게시글에 좋아요를 눌렀어요!": {
		"en": "Someone liked your post!", "vi": "Có người đã thích bài viết của bạn!",
		"th": "มีคนถูกใจโพสต์ของคุณ!", "id": "Seseorang menyukai postinganmu!"},
	"누군가 당신의 댓글에 좋아요를 눌렀어요!": {
		"en": "Someone liked your comment!", "vi": "Có người đã thích bình luận của bạn!",
		"th": "มีคนถูกใจความคิดเห็นของคุณ!", "id": "Seseorang menyukai komentarmu!"},
	"(광고) %s 신곡, 이제 TJ에서 불러요": {
		"en": "(광고) New %s song on TJ", "vi": "(광고) Bài mới của %s đã có trên TJ",
		"th": "(광고) เพลงใหม่ของ %s มาแล้วบน TJ", "id": "(광고) Lagu baru %s sudah ada di TJ"},
	"(광고) %s 신곡 외 %d곡이 TJ에 나왔어요": {
		"en": "(광고) New %s song and %d more on TJ", "vi": "(광고) Bài mới của %s và %d bài khác đã có trên TJ",
		"th": "(광고) เพลงใหม่ของ %s และอีก %d เพลงมาแล้วบน TJ", "id": "(광고) Lagu baru %s dan %d lagu lain ada di TJ"},
	"'%s' TJ %d번 · 수신거부: 설정 > 노래 알림": {
		"en": "'%s' TJ %d · Opt out: Settings > Song reminders", "vi": "'%s' TJ %d · Từ chối nhận: Cài đặt > Nhắc nhở bài hát",
		"th": "'%s' TJ %d · ยกเลิกรับ: การตั้งค่า > แจ้งเตือนเพลง", "id": "'%s' TJ %d · Berhenti menerima: Pengaturan > Pengingat lagu"},
	"(광고) 싱송생송 노래방 차트 %d위": {
		"en": "(광고) SingSong karaoke chart: #%d", "vi": "(광고) Bảng xếp hạng karaoke SingSong: hạng %d",
		"th": "(광고) ชาร์ตคาราโอเกะ SingSong อันดับ %d", "id": "(광고) Tangga lagu karaoke SingSong: #%d"},
	"(광고) 싱송생송 또래 차트 %d위": {
		"en": "(광고) SingSong chart for your age: #%d", "vi": "(광고) Bảng xếp hạng SingSong cho lứa tuổi của bạn: hạng %d",
		"th": "(광고) ชาร์ต SingSong ของวัยคุณ อันดับ %d", "id": "(광고) Tangga lagu SingSong untuk usiamu: #%d"},
	"'%s' · 아직 안 담았어요 · 수신거부: 설정 > 노래 알림": {
		"en": "'%s' · Not saved yet · Opt out: Settings > Song reminders", "vi": "'%s' · Bạn chưa lưu · Từ chối nhận: Cài đặt > Nhắc nhở bài hát",
		"th": "'%s' · ยังไม่ได้บันทึก · ยกเลิกรับ: การตั้งค่า > แจ้งเตือนเพลง", "id": "'%s' · Belum disimpan · Berhenti menerima: Pengaturan > Pengingat lagu"},
}

// pushIn is ko in the phone's language. What people wrote is not in the table and goes out as it is.
func pushIn(lang, ko string, args ...any) string {
	if text := pushTexts[ko][lang]; text != "" {
		ko = text
	}
	if len(args) == 0 {
		return ko // an announcement may hold a %
	}
	return fmt.Sprintf(ko, args...)
}

// songNamesIn is the song and artist as a foreigner reads them; what we have no foreign name for stays.
func songNamesIn(ctx context.Context, db *sql.DB, lang string, songID int64, name, artist string) (string, string, error) {
	if lang == "" {
		return name, artist, nil
	}
	var en, roman, artistEn string
	err := db.QueryRowContext(ctx, `select name_en, name_roman, artist_en from song_foreign_name where song_info_id = $1`, songID).Scan(&en, &roman, &artistEn)
	if errors.Is(err, sql.ErrNoRows) {
		return name, artist, nil
	}
	if err != nil {
		return "", "", err
	}
	title, _ := singTitle(name, en, roman)
	if artistEn != "" {
		artist = artistEn
	}
	return title, artist, nil
}
