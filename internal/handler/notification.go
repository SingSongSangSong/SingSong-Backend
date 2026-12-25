package handler

import (
	"SingSong-Server/internal/db/models"
	"SingSong-Server/internal/pkg"
	"context"
	"database/sql"
	firebase "firebase.google.com/go/v4"
	"firebase.google.com/go/v4/messaging"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/volatiletech/sqlboiler/v4/queries/qm"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// todo: https://firebase.google.com/docs/cloud-messaging/send-message?hl=ko#go
// todo: 제목에 게시글 제목이나 댓글내용을 알려줘야하는지 생각해보기!

type AnnouncementRequest struct {
	Title string `json:"title"`
	Body  string `json:"body"`
}

// SendAnnouncement godoc
// @Summary      디바이스 토큰이 활성화된 모든 유저에게 공지사항 전송
// @Description  공지사항 전송
// @Tags         Notification
// @Accept       json
// @Produce      json
// @Param        AnnouncementRequest  body   AnnouncementRequest  true  "알림 내용"
// @Success      200 {object} pkg.BaseResponseStruct{} "성공"
// @Router       /v1/notifications/announcements [post]
func SendAnnouncement(db *sql.DB, firebaseApp *firebase.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		announcementRequest := &AnnouncementRequest{}
		if err := c.ShouldBindJSON(&announcementRequest); err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - "+err.Error(), nil)
			return
		}

		members, err := models.Members(
			qm.Where("deleted_at is null"),
		).All(context.Background(), db)
		if err != nil {
			log.Printf("error fetching members: %v", err)
			return
		}
		receiverIds := make([]int64, len(members))
		for i, v := range members {
			receiverIds[i] = v.MemberID
		}

		notification := NotificationMessage{
			Title:             announcementRequest.Title,
			Body:              announcementRequest.Body,
			ReceiverMemberIds: receiverIds,
			ScreenType:        HomeScreen,
			ScreenTypeId:      0,
		}
		go SendNotification(db, firebaseApp, notification)
		go SaveNotificationHistory(db, notification)

		pkg.BaseResponse(c, http.StatusOK, "success", nil)
	}
}

// ScreenType 정의
type ScreenType string

// 허용되는 알림 타입
const (
	// 필요한 다른 알림 타입을 추가 가능
	SongScreen ScreenType = "SONG"
	PostScreen ScreenType = "POST"
	HomeScreen ScreenType = "HOME"
)

type NotificationMessage struct {
	Title             string  // 알림 제목
	Body              string  // 알림 내용
	ReceiverMemberIds []int64 // 수신자 ID
	ScreenType        ScreenType
	ScreenTypeId      int64 // 게시글ID or 쏭ID
}

func SendNotification(db *sql.DB, firebaseApp *firebase.App, notificationMessage NotificationMessage) {
	var deepLink string
	var err error
	if notificationMessage.ScreenType == HomeScreen {
		deepLink = CreateHomeDeepLink()
	} else if notificationMessage.ScreenType == SongScreen {
		deepLink, err = CreateSongDeepLink(db, notificationMessage.ScreenTypeId)
		if err != nil {
			log.Printf("error creating song deepLink: %v", err)
			return
		}
	} else if notificationMessage.ScreenType == PostScreen {
		deepLink, err = CreatePostDeepLink(db, notificationMessage.ScreenTypeId)
		if err != nil {
			log.Printf("error creating post deepLink: %v", err)
			return
		}
	} else {
		log.Printf("invalid screen type")
		return
	}

	// firebase 초기화에 실패해 nil이면 푸시만 건너뛴다. 고루틴에서 패닉하면 서버가 죽는다.
	if firebaseApp == nil {
		log.Printf("firebase app is nil - skip push")
		return
	}
	ctx := context.Background()
	client, err := firebaseApp.Messaging(ctx)
	if err != nil {
		log.Printf("error getting Messaging client: %v", err)
		return
	}

	receiverIds := notificationMessage.ReceiverMemberIds
	if len(receiverIds) == 0 {
		return
	}

	rows, err := db.QueryContext(ctx, `select coalesce(lang, ''), device_token from member_device_token
		where member_id = any($1) and is_activate = true and deleted_at is null`, receiverIds)
	if err != nil {
		log.Printf("error - %v", err)
		return
	}
	defer rows.Close()
	tokensByLang := map[string][]string{}
	for rows.Next() {
		var lang, token string
		if err := rows.Scan(&lang, &token); err != nil {
			log.Printf("error - %v", err)
			return
		}
		tokensByLang[lang] = append(tokensByLang[lang], token)
	}
	if err := rows.Err(); err != nil {
		log.Printf("error - %v", err)
		return
	}

	for lang, tokens := range tokensByLang {
		title := pushIn(lang, notificationMessage.Title)
		// 500개씩 나누어서 전송
		const batchSize = 500
		for start := 0; start < len(tokens); start += batchSize {
			end := start + batchSize
			if end > len(tokens) {
				end = len(tokens)
			}
			batchTokens := tokens[start:end]

			message := &messaging.MulticastMessage{
				Notification: &messaging.Notification{
					Title: title,
					Body:  notificationMessage.Body,
				},
				Data: map[string]string{
					"screenType": string(notificationMessage.ScreenType),
					"screenId":   strconv.FormatInt(notificationMessage.ScreenTypeId, 10),
					"deepLink":   deepLink,
				},
				Android: &messaging.AndroidConfig{
					Priority: "high",
					Notification: &messaging.AndroidNotification{
						Sound:     "default",
						ChannelID: "default-channel-id",
					},
				},
				APNS: &messaging.APNSConfig{
					Headers: map[string]string{
						"apns-priority": "10",
					},
					Payload: &messaging.APNSPayload{
						Aps: &messaging.Aps{
							Alert: &messaging.ApsAlert{
								Title: title,
								Body:  notificationMessage.Body,
							},
						},
					},
				},
				Tokens: batchTokens,
			}

			br, err := client.SendEachForMulticast(ctx, message)
			if err != nil {
				log.Printf("error sending notifications - %s", err.Error())
				continue // 다른 언어로 받을 사람까지 못 받으면 안 된다
			}
			if br.FailureCount > 0 {
				var failedTokens []string
				//todo: request entity was not found 처리필요?
				for _, resp := range br.Responses {
					if !resp.Success {
						failedTokens = append(failedTokens, resp.Error.Error())
					}
				}
				fmt.Printf("List of tokens that caused failures: %v\n", failedTokens)
			}
		}
	}
}

// FirebasePushSend: PushSend의 실제 구현. app이 nil이면 nil. 토큰은 로그에 남기지 않는다.
func FirebasePushSend(app *firebase.App) PushSend {
	if app == nil {
		return nil
	}
	// 클라이언트는 처음 보낼 때 만든다: 잘못된 인자·dry-run은 firebase 문제와 상관없이 돌아야 한다.
	newClient := sync.OnceValues(func() (*messaging.Client, error) { return app.Messaging(context.Background()) })
	return func(ctx context.Context, tokens []string, title, body string, data map[string]string) (int, error) {
		now := pushClock()
		expiry := pushExpiry(now)
		ttl := expiry.Sub(now)
		if ttl <= 0 {
			return len(tokens), fmt.Errorf("push expired: past 21:00 KST")
		}
		client, err := newClient()
		if err != nil {
			return len(tokens), fmt.Errorf("messaging client: %w", err)
		}
		const batchSize = 500
		failed := 0
		for start := 0; start < len(tokens); start += batchSize {
			br, err := client.SendEachForMulticast(ctx, &messaging.MulticastMessage{
				Notification: &messaging.Notification{Title: title, Body: body},
				Data:         data,
				Android: &messaging.AndroidConfig{
					Priority:     "high",
					TTL:          &ttl,
					Notification: &messaging.AndroidNotification{Sound: "default", ChannelID: "default-channel-id"},
				},
				APNS: &messaging.APNSConfig{
					Headers: map[string]string{"apns-priority": "10", "apns-expiration": strconv.FormatInt(expiry.Unix(), 10)},
					Payload: &messaging.APNSPayload{Aps: &messaging.Aps{Alert: &messaging.ApsAlert{Title: title, Body: body}}},
				},
				Tokens: tokens[start:min(start+batchSize, len(tokens))],
			})
			if err != nil {
				return failed + len(tokens) - start, err
			}
			failed += br.FailureCount
			// 배치마다 첫 실패 이유만. 토큰은 남기지 않는다.
			if i := slices.IndexFunc(br.Responses, func(r *messaging.SendResponse) bool { return !r.Success }); i >= 0 {
				log.Printf("push: %d failed, first: %v", br.FailureCount, br.Responses[i].Error)
			}
		}
		return failed, nil
	}
}

// 알림 허용을 하지 않은 사람도 앱 내에서 알림을 볼 수 있도록 하기 위해 따로 저장함
func SaveNotificationHistory(db *sql.DB, notificationMessage NotificationMessage) {
	ctx := context.Background()
	if len(notificationMessage.ReceiverMemberIds) == 0 {
		return
	}

	// 배치 삽입
	values := make([]interface{}, 0, len(notificationMessage.ReceiverMemberIds)*5)
	placeholders := make([]string, len(notificationMessage.ReceiverMemberIds))

	for i, memberId := range notificationMessage.ReceiverMemberIds {
		values = append(values,
			memberId,
			notificationMessage.Title,
			notificationMessage.Body,
			string(notificationMessage.ScreenType),
			notificationMessage.ScreenTypeId,
		)
		placeholders[i] = fmt.Sprintf("($%d, $%d, $%d, $%d, $%d, false)", i*5+1, i*5+2, i*5+3, i*5+4, i*5+5)
	}

	query := fmt.Sprintf(`
		INSERT INTO notification_history (member_id, title, body, screen_type, screen_type_id, is_read) 
		VALUES %s`, strings.Join(placeholders, ","))

	_, err := db.ExecContext(ctx, query, values...)
	if err != nil {
		log.Printf("error inserting notification history: %v", err)
	}
}

func ToUniqueMemberIds(memberIds []int64) []int64 {
	uniqueMemberIds := make(map[int64]struct{})
	for _, id := range memberIds {
		uniqueMemberIds[id] = struct{}{}
	}
	var result []int64
	for id := range uniqueMemberIds {
		result = append(result, id)
	}
	return result
}

// 게시글에 그냥 댓글이 달렸다는 알림 => 게시글 작성자에게는 꼭 알림
func NotifyCommentOnPost(db *sql.DB, firebaseApp *firebase.App, senderId int64, postId int64, commentContent string) {
	post, err := models.Posts(
		qm.Where("post_id = ? and deleted_at is null", postId),
	).One(context.Background(), db)
	if err != nil {
		log.Printf("error fetching post: %v", err)
		return
	}
	if post.MemberID == senderId {
		return
	}
	receiverId := make([]int64, 0, 1)
	receiverId = append(receiverId, post.MemberID)

	notification := NotificationMessage{
		Title:             "게시글에 새로운 댓글이 달렸어요!",
		Body:              commentContent,
		ReceiverMemberIds: receiverId,
		ScreenType:        PostScreen,
		ScreenTypeId:      postId,
	}
	SendNotification(db, firebaseApp, notification)
	SaveNotificationHistory(db, notification)
}

// 게시글 대댓글 => 게시글 작성자와, 부모댓글/대댓글 작성자들에게 알림
func NotifyRecommentOnPostComment(db *sql.DB, firebaseApp *firebase.App, senderId int64, parentPostCommentId int64, postId int64, commentContent string) {
	// 게시글 작성자
	post, err := models.Posts(
		qm.Where("post_id = ? and deleted_at is null", postId),
	).One(context.Background(), db)
	if err != nil {
		log.Printf("error fetching post: %v", err)
		return
	}
	if post.MemberID == senderId {
		return
	}

	// 부모댓글 작성자
	parentComment, err := models.PostComments(
		qm.Where("post_comment_id = ? and deleted_at is null", parentPostCommentId),
	).One(context.Background(), db)
	if err != nil {
		log.Printf("error fetching parent post comment: "+err.Error(), err)
		return
	}

	// 답댓글 작성자
	babyComments, err := models.PostComments(
		qm.Where("parent_post_comment_id = ? and deleted_at is null", parentPostCommentId),
	).All(context.Background(), db)
	if err != nil {
		log.Printf("error fetching baby post comments: %v", err)
		return
	}

	var receiverIds []int64
	for _, v := range babyComments {
		if v.MemberID != senderId { // senderId와 다른 멤버만 추가
			receiverIds = append(receiverIds, v.MemberID)
		}
	}
	if post.MemberID != senderId {
		receiverIds = append(receiverIds, post.MemberID)
	}
	if parentComment.MemberID != senderId {
		receiverIds = append(receiverIds, parentComment.MemberID)
	}

	if len(receiverIds) == 0 || receiverIds == nil { // 알림 보낼게 없다면 리턴
		return
	}

	receiverIds = ToUniqueMemberIds(receiverIds)

	notification := NotificationMessage{
		Title:             "댓글에 새로운 답글이 달렸어요!",
		Body:              commentContent,
		ReceiverMemberIds: receiverIds,
		ScreenType:        PostScreen,
		ScreenTypeId:      postId,
	}
	SendNotification(db, firebaseApp, notification)
	SaveNotificationHistory(db, notification)
}

// 노래 댓글에 답글이 달렸다는 알림 보내기 => 부모댓글/대댓글 작성자들에게 알림
func NotifyRecommentOnSongComment(db *sql.DB, firebaseApp *firebase.App, senderId int64, parentCommentId int64, songId int64, commentContent string) {
	// 부모댓글 작성자
	parentComment, err := models.Comments(
		qm.Where("comment_id = ? and deleted_at is null", parentCommentId),
	).One(context.Background(), db)
	if err != nil {
		log.Printf("error fetching parent song comment: "+err.Error(), err)
		return
	}

	// 답댓글 작성자
	babyComments, err := models.Comments(
		qm.Where("parent_comment_id = ? and deleted_at is null", parentCommentId),
	).All(context.Background(), db)
	if err != nil {
		log.Printf("error baby comments: %v", err)
		return
	}

	var receiverIds []int64
	for _, v := range babyComments {
		if v.MemberID != senderId {
			receiverIds = append(receiverIds, v.MemberID)
		}
	}
	if parentComment.MemberID != senderId {
		receiverIds = append(receiverIds, parentComment.MemberID)
	}

	if len(receiverIds) == 0 || receiverIds == nil { // 알림 보낼게 없다면 리턴
		return
	}

	receiverIds = ToUniqueMemberIds(receiverIds)

	notification := NotificationMessage{
		Title:             "댓글에 새로운 답글이 달렸어요!",
		Body:              commentContent,
		ReceiverMemberIds: receiverIds,
		ScreenType:        SongScreen,
		ScreenTypeId:      songId,
	}
	SendNotification(db, firebaseApp, notification)
	SaveNotificationHistory(db, notification)
}

// 게시글 좋아요 -> 게시글 작성자에게 알림
func NotifyLikeOnPost(db *sql.DB, firebaseApp *firebase.App, senderId int64, postId int64, postTitle string) {
	post, err := models.Posts(
		qm.Where("post_id = ? and deleted_at is null", postId),
	).One(context.Background(), db)
	if err != nil {
		log.Printf("error fetching post: %v", err)
		return
	}
	if post.MemberID == senderId {
		return
	}

	receiverId := make([]int64, 0, 1)
	receiverId = append(receiverId, post.MemberID)

	notification := NotificationMessage{
		Title:             "누군가 당신의 게시글에 좋아요를 눌렀어요!",
		Body:              postTitle,
		ReceiverMemberIds: receiverId,
		ScreenType:        PostScreen,
		ScreenTypeId:      postId,
	}
	SendNotification(db, firebaseApp, notification)
	SaveNotificationHistory(db, notification)
}

// 게시글 댓글 좋아요 -> 댓글 작성자에게 알림
func NotifyLikeOnPostComment(db *sql.DB, firebaseApp *firebase.App, senderId int64, postCommentId int64, postId int64, commentContent string) {
	postComment, err := models.PostComments(
		qm.Where("post_comment_id = ? and deleted_at is null", postCommentId),
	).One(context.Background(), db)
	if err != nil {
		log.Printf("error fetching post comment: "+err.Error(), err)
		return
	}
	if postComment.MemberID == senderId {
		return
	}

	receiverId := make([]int64, 0, 1)
	receiverId = append(receiverId, postComment.MemberID)

	notification := NotificationMessage{
		Title:             "누군가 당신의 댓글에 좋아요를 눌렀어요!",
		Body:              commentContent,
		ReceiverMemberIds: receiverId,
		ScreenType:        PostScreen,
		ScreenTypeId:      postId,
	}
	SendNotification(db, firebaseApp, notification)
	SaveNotificationHistory(db, notification)
}

// 노래 댓글 좋아요 -> 노래 댓글 작성자에게 알림
func NotifyLikeOnSongComment(db *sql.DB, firebaseApp *firebase.App, senderId int64, songCommentId int64, songId int64, commentContent string) {
	songComment, err := models.Comments(
		qm.Where("comment_id = ? and deleted_at is null", songCommentId),
	).One(context.Background(), db)
	if err != nil {
		log.Printf("error fetching song comment: "+err.Error(), err)
		return
	}
	if songComment.MemberID == senderId {
		return
	}

	receiverId := make([]int64, 0, 1)
	receiverId = append(receiverId, songComment.MemberID)

	notification := NotificationMessage{
		Title:             "누군가 당신의 댓글에 좋아요를 눌렀어요!",
		Body:              commentContent,
		ReceiverMemberIds: receiverId,
		ScreenType:        SongScreen,
		ScreenTypeId:      songId,
	}
	SendNotification(db, firebaseApp, notification)
	SaveNotificationHistory(db, notification)
}

type NotificationPageResponse struct {
	Notifications []NotificationResponse `json:"notifications"`
	LastCursor    int64                  `json:"lastCursor"`
}

type NotificationResponse struct {
	NotificationId int64     `json:"notificationId"`
	Title          string    `json:"title"`
	Body           string    `json:"body"`
	DeepLink       string    `json:"deepLink"`
	ScreenType     string    `json:"screenType"`
	ScreenTypeId   int64     `json:"screenTypeId"`
	IsRead         bool      `json:"isRead"`
	CreatedAt      time.Time `json:"createdAt"`
}

// ListNotifications godoc
// @Summary      내게 온 알림 목록 조회 (커서 기반 페이징)
// @Description  내게 온 알림 목록 조회 (커서 기반 페이징)
// @Tags         Notification
// @Accept       json
// @Produce      json
// @Param        cursor query int false "마지막에 조회했던 커서의 notificationId(이전 요청에서 lastCursor값을 주면 됨), 없다면 default로 가장 최신 알림부터 조회"
// @Param        size query int false "한번에 조회할 알림 개수. 입력하지 않는다면 기본값인 20개씩 조회"
// @Success      200 {object} pkg.BaseResponseStruct{data=NotificationPageResponse} "성공"
// @Failure      400 "query param 값이 들어왔는데, 숫자가 아니라면 400 실패"
// @Failure      500 "서버 에러일 경우 500 실패"
// @Router       /v1/notifications/my [get]
// @Security BearerAuth
func ListNotifications(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		memberId, exists := c.Get("memberId")
		if !exists {
			pkg.SendToSentryWithStack(c, fmt.Errorf("memberId not found in context"))
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - memberId not found", nil)
			return
		}

		sizeStr := c.DefaultQuery("size", defaultSize)
		sizeInt, err := strconv.Atoi(sizeStr)
		if err != nil || sizeInt < 0 {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - invalid size parameter", nil)
			return
		}

		cursorStr := c.DefaultQuery("cursor", "9223372036854775807") //int64 최대값
		cursorInt, err := strconv.ParseInt(cursorStr, 10, 64)
		if err != nil || cursorInt < 0 {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - invalid cursor parameter", nil)
			return
		}

		notifications, err := models.NotificationHistories(
			qm.Where("member_id = ?", memberId),
			qm.And("notification_history_id < ?", cursorInt),
			qm.And("kind is null"), // 광고 알림은 알림함에서 뺀다
			qm.OrderBy("notification_history_id desc"),
			qm.Limit(sizeInt),
		).All(c.Request.Context(), db)
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}
		if len(notifications) == 0 {
			pkg.BaseResponse(c, http.StatusOK, "success", NotificationPageResponse{[]NotificationResponse{}, 0})
			return
		}

		response := make([]NotificationResponse, 0, len(notifications))
		for _, notification := range notifications {
			var deepLink string
			if notification.ScreenType.String == string(HomeScreen) {
				deepLink = CreateHomeDeepLink()
			} else if notification.ScreenType.String == string(SongScreen) {
				deepLink, err = CreateSongDeepLink(db, notification.ScreenTypeID.Int64)
				if err != nil {
					log.Printf("error creating song deepLink: %v", err)
					deepLink = ""
				}
			} else if notification.ScreenType.String == string(PostScreen) {
				deepLink, err = CreatePostDeepLink(db, notification.ScreenTypeID.Int64)
				if err != nil {
					log.Printf("error creating post deepLink: %v", err)
					deepLink = ""
				}
			} else {
				deepLink = ""
			}
			response = append(response, NotificationResponse{
				NotificationId: notification.NotificationHistoryID,
				Title:          notification.Title,
				Body:           notification.Body,
				ScreenType:     notification.ScreenType.String,
				ScreenTypeId:   notification.ScreenTypeID.Int64,
				DeepLink:       deepLink,
				IsRead:         notification.IsRead.Bool,
				CreatedAt:      notification.CreatedAt.Time,
			})
		}

		pkg.BaseResponse(c, http.StatusOK, "success", NotificationPageResponse{response, response[len(response)-1].NotificationId})
	}
}

type TestNotificationRequest struct {
	Title       string `json:"title"`
	Body        string `json:"body"`
	DeviceToken string `json:"deviceToken"`
}

// TestNotification godoc
// @Summary      알림이 잘 전송되는지 테스트
// @Description  알림이 잘 전송되는지 테스트
// @Tags         Notification
// @Accept       json
// @Produce      json
// @Param        TestNotificationRequest  body   TestNotificationRequest  true  "알림 내용"
// @Success      200 {object} pkg.BaseResponseStruct{} "성공"
// @Router       /v1/notifications/test [post]
func TestNotification(db *sql.DB, firebaseApp *firebase.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		testRequest := &TestNotificationRequest{}
		if err := c.ShouldBindJSON(&testRequest); err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - "+err.Error(), nil)
			return
		}

		if firebaseApp == nil {
			pkg.BaseResponse(c, http.StatusServiceUnavailable, "error - firebase not configured", nil)
			return
		}
		ctx := context.Background()
		client, err := firebaseApp.Messaging(ctx)
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error getting Messaging client: "+err.Error(), nil)
			return
		}

		deepLink, err := CreateSongDeepLink(db, 15818)
		//deepLink, err := CreatePostDeepLink(db, 84)
		//deepLink := CreateHomeDeepLink()
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error "+err.Error(), nil)
			return
		}
		log.Printf("deepLink: %v", deepLink)

		message := &messaging.Message{
			Notification: &messaging.Notification{
				Title: testRequest.Title,
				Body:  testRequest.Body,
			},
			Data: map[string]string{
				"screenType": string(HomeScreen),
				"screenId":   strconv.FormatInt(0, 10),
				"deepLink":   deepLink,
			},
			Android: &messaging.AndroidConfig{
				Priority: "high",
				Notification: &messaging.AndroidNotification{
					Sound:     "default",
					ChannelID: "default-channel-id",
				},
			},
			APNS: &messaging.APNSConfig{
				Headers: map[string]string{
					"apns-priority": "10",
				},
				Payload: &messaging.APNSPayload{
					Aps: &messaging.Aps{
						Alert: &messaging.ApsAlert{
							Title: testRequest.Title,
							Body:  testRequest.Body,
						},
					},
				},
			},
			Token: testRequest.DeviceToken,
		}

		_, err = client.Send(ctx, message)
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error sending notification - "+err.Error(), nil)
			return
		}

		pkg.BaseResponse(c, http.StatusOK, "success", nil)
	}
}
