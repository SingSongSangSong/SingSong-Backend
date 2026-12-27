package handler

import (
	"context"
	"database/sql"
	"fmt"
)

// pushTexts: 서버 푸시 문구를 폰의 언어로. 열쇠는 한국어 문구다.
// 광고는 어느 언어든 "(광고)"로 시작하고 수신거부 방법을 적는다(정보통신망법 50조). 메뉴 이름은 앱의 번역과 같게 쓴다.
var pushTexts = map[string]map[string]string{
	"게시글에 새로운 댓글이 달렸어요!": {
		"en": "New comment on your post!", "vi": "Bài viết của bạn có bình luận mới!",
		"th": "มีความคิดเห็นใหม่ในโพสต์ของคุณ!", "id": "Ada komentar baru di postinganmu!",
		"zh": "你的帖子有新评论！", "zh-TW": "你的貼文有新留言！",
		"ja": "投稿に新しいコメントが付きました！"},
	"댓글에 새로운 답글이 달렸어요!": {
		"en": "New reply to a comment!", "vi": "Bình luận có phản hồi mới!",
		"th": "มีการตอบกลับความคิดเห็นใหม่!", "id": "Ada balasan baru di komentar!",
		"zh": "评论有新回复！", "zh-TW": "留言有新回覆！",
		"ja": "コメントに新しい返信が付きました！"},
	"누군가 당신의 게시글에 좋아요를 눌렀어요!": {
		"en": "Someone liked your post!", "vi": "Có người đã thích bài viết của bạn!",
		"th": "มีคนถูกใจโพสต์ของคุณ!", "id": "Seseorang menyukai postinganmu!",
		"zh": "有人赞了你的帖子！", "zh-TW": "有人對你的貼文按讚！",
		"ja": "あなたの投稿に「いいね」が付きました！"},
	"누군가 당신의 댓글에 좋아요를 눌렀어요!": {
		"en": "Someone liked your comment!", "vi": "Có người đã thích bình luận của bạn!",
		"th": "มีคนถูกใจความคิดเห็นของคุณ!", "id": "Seseorang menyukai komentarmu!",
		"zh": "有人赞了你的评论！", "zh-TW": "有人對你的留言按讚！",
		"ja": "あなたのコメントに「いいね」が付きました！"},
	"누가 내 노래를 담아 갔어요": {
		"en": "Someone saved your song", "vi": "Có người đã lưu bài hát của bạn",
		"th": "มีคนบันทึกเพลงของคุณ", "id": "Seseorang menyimpan lagumu",
		"zh": "有人收藏了你唱的歌", "zh-TW": "有人收藏了你唱的歌",
		"ja": "あなたの歌を誰かが保存しました"},
	"(광고) %s 신곡, 이제 TJ에서 불러요": {
		"en": "(광고) New %s song on TJ", "vi": "(광고) Bài mới của %s đã có trên TJ",
		"th": "(광고) เพลงใหม่ของ %s มาแล้วบน TJ", "id": "(광고) Lagu baru %s sudah ada di TJ",
		"zh": "(광고) %s 的新歌已在 TJ 上架", "zh-TW": "(광고) %s 的新歌已在 TJ 上架",
		"ja": "(광고) %sの新曲がTJに入りました"},
	"(광고) %s 신곡 외 %d곡이 TJ에 나왔어요": {
		"en": "(광고) New %s song and %d more on TJ", "vi": "(광고) Bài mới của %s và %d bài khác đã có trên TJ",
		"th": "(광고) เพลงใหม่ของ %s และอีก %d เพลงมาแล้วบน TJ", "id": "(광고) Lagu baru %s dan %d lagu lain ada di TJ",
		"zh": "(광고) %s 的新歌和另外 %d 首歌已在 TJ 上架", "zh-TW": "(광고) %s 的新歌和另外 %d 首歌已在 TJ 上架",
		"ja": "(광고) %sの新曲ほか%d曲がTJに入りました"},
	"'%s' TJ %d번 · 수신거부: 설정 > 노래 알림": {
		"en": "'%s' TJ %d · Opt out: Settings > Song reminders", "vi": "'%s' TJ %d · Từ chối nhận: Cài đặt > Nhắc nhở bài hát",
		"th": "'%s' TJ %d · ยกเลิกรับ: การตั้งค่า > แจ้งเตือนเพลง", "id": "'%s' TJ %d · Berhenti menerima: Pengaturan > Pengingat lagu",
		"zh": "《%s》 TJ %d · 拒收：设置 > 歌曲提醒", "zh-TW": "《%s》 TJ %d · 拒收：設定 > 歌曲提醒",
		"ja": "「%s」 TJ %d · 受信拒否: 設定 > 曲のお知らせ"},
	"(광고) 싱송생송 노래방 차트 %d위": {
		"en": "(광고) SingSong karaoke chart: #%d", "vi": "(광고) Bảng xếp hạng karaoke SingSong: hạng %d",
		"th": "(광고) ชาร์ตคาราโอเกะ SingSong อันดับ %d", "id": "(광고) Tangga lagu karaoke SingSong: #%d",
		"zh": "(광고) SingSong KTV 排行榜第 %d 名", "zh-TW": "(광고) SingSong KTV 排行榜第 %d 名",
		"ja": "(광고) SingSong カラオケランキング %d位"},
	"(광고) 싱송생송 또래 차트 %d위": {
		"en": "(광고) SingSong chart for your age: #%d", "vi": "(광고) Bảng xếp hạng SingSong cho lứa tuổi của bạn: hạng %d",
		"th": "(광고) ชาร์ต SingSong ของวัยคุณ อันดับ %d", "id": "(광고) Tangga lagu SingSong untuk usiamu: #%d",
		"zh": "(광고) SingSong 同龄人排行榜第 %d 名", "zh-TW": "(광고) SingSong 同齡人排行榜第 %d 名",
		"ja": "(광고) SingSong 同年代ランキング %d位"},
	"'%s' · 아직 안 담았어요 · 수신거부: 설정 > 노래 알림": {
		"en": "'%s' · Not saved yet · Opt out: Settings > Song reminders", "vi": "'%s' · Bạn chưa lưu · Từ chối nhận: Cài đặt > Nhắc nhở bài hát",
		"th": "'%s' · ยังไม่ได้บันทึก · ยกเลิกรับ: การตั้งค่า > แจ้งเตือนเพลง", "id": "'%s' · Belum disimpan · Berhenti menerima: Pengaturan > Pengingat lagu",
		"zh": "《%s》 · 还没有收藏 · 拒收：设置 > 歌曲提醒", "zh-TW": "《%s》 · 還沒有收藏 · 拒收：設定 > 歌曲提醒",
		"ja": "「%s」 · まだ保存していません · 受信拒否: 設定 > 曲のお知らせ"},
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
	found, err := foreignNames(ctx, db, []int64{songID})
	if err != nil {
		return "", "", err
	}
	f := found[songID]
	title, _ := singTitle(name, f.NameEn, f.NameRoman)
	if f.ArtistEn != "" {
		artist = f.ArtistEn
	}
	return title, artist, nil
}
