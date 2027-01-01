package router

import (
	"SingSong-Server/conf"
	"SingSong-Server/internal/airec"
	"SingSong-Server/internal/handler"
	"SingSong-Server/middleware"
	"context"
	"database/sql"
	firebase "firebase.google.com/go/v4"
	"github.com/getsentry/sentry-go"
	sentrygin "github.com/getsentry/sentry-go/gin"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

// cachedVocab wraps airec.LoadVocab with a 1h cache; errors are not cached.
func cachedVocab(db *sql.DB) func(context.Context) (airec.Vocab, error) {
	var mu sync.Mutex
	var v airec.Vocab
	var at time.Time
	return func(ctx context.Context) (airec.Vocab, error) {
		mu.Lock()
		defer mu.Unlock()
		if !at.IsZero() && time.Since(at) < time.Hour {
			return v, nil
		}
		nv, err := airec.LoadVocab(ctx, db)
		if err != nil {
			return airec.Vocab{}, err
		}
		v, at = nv, time.Now()
		return v, nil
	}
}

func sentryOptions() sentry.ClientOptions {
	return sentry.ClientOptions{
		Dsn:              conf.SentryConfigInstance.Dsn,
		EnableTracing:    false, // 무료 플랜이므로 trace 비활성화
		TracesSampleRate: 1.0,
		Environment:      conf.Env,
		BeforeSend: func(e *sentry.Event, _ *sentry.EventHint) *sentry.Event {
			if e.Request != nil {
				delete(e.Request.Headers, "Cf-Connecting-Ip")
				// 코노 방과 외국인용 화면의 검색어·이름, 어느 코노에서 불렀는지는 남기지 않는다
				if strings.Contains(e.Request.URL, "/api/room/") || strings.Contains(e.Request.URL, "/api/sing/") || strings.Contains(e.Request.URL, "/api/v1/konos/songs") {
					e.Request.Data = ""
				}
			}
			return e
		},
	}
}

func SetupRouter(db *sql.DB, rdb *redis.Client, firebaseApp *firebase.App) *gin.Engine {
	if err := sentry.Init(sentryOptions()); err != nil {
		log.Printf("Sentry initialization failed: %v\n", err)
	}

	//gin.SetMode(gin.ReleaseMode)
	// gin.Default() 로거는 쿼리스트링을 그대로 찍는다. /konos의 좌표 범위가 IP와 함께 로그에 남지 않게 뺀다.
	r := gin.New()
	r.Use(gin.LoggerWithConfig(gin.LoggerConfig{
		SkipPaths: []string{"/api/v1/konos", "/api/v1/konos/songs"},
		Skip: func(c *gin.Context) bool { // 앞은 2초마다 오고, 뒤는 주소에 고른 곡이 있다
			return (c.FullPath() == "/api/room/:code/state" || c.FullPath() == "/api/sing/s/:ids") && c.Writer.Status() < 500
		},
	}), gin.Recovery())

	aiDeps := airec.Deps{DB: db, RDB: rdb, Gemini: airec.NewGeminiFromEnv(), Vocab: cachedVocab(db), Now: time.Now}

	// sentry
	r.Use(sentrygin.New(sentrygin.Options{
		Repanic: true,
	}))

	// CORS 설정 추가
	r.Use(middleware.CORSMiddleware())

	// 버전 확인
	// 관리용 쓰기 API(버전 갱신, 평가 선택지 추가, 전체 공지, 시험 푸시)는 X-Admin-Token이 맞을 때만
	admin := middleware.AdminMiddleware(conf.AuthConfigInstance.ADMIN_TOKEN)

	version := r.Group("/api/v1/version")
	{
		version.GET("/", handler.AllVersion(db))
		version.POST("/check", handler.VersionCheck(db))
		version.POST("/update", admin, handler.VersionUpdate(db))
	}

	r.GET("/", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"message": "Welcome to SingSong-Server"}) })

	// k8s probe용: 인증 없음, DB와 Redis가 모두 응답해야 200.
	r.GET("/health", func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()
		if err := db.PingContext(ctx); err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "db unavailable"})
			return
		}
		if err := rdb.Ping(ctx).Err(); err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "redis unavailable"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})

	// 추천 엔드포인트 설정
	recommend := r.Group("/api/v1/recommend")
	//recommend.Use(middleware.AuthMiddleware()) // 추천 엔드포인트 전체에서 인증을 쓴다면 이렇게도 가능
	{
		recommend.POST("/home", handler.HomeRecommendation(db, rdb))
		recommend.POST("/refresh", middleware.AuthMiddleware(db), handler.RefreshRecommendation(db, rdb)) //일단 새로고침에만 적용
		recommend.GET("/sing-now", middleware.AuthMiddleware(db), handler.SingNow(db, aiDeps))
		recommend.GET("/similar", middleware.AuthMiddleware(db), handler.SimilarSongs(db, aiDeps))
		recommend.GET("/popular-sung", middleware.AuthMiddleware(db), handler.PopularSung(db))
	}

	quiz := r.Group("/api/v1/quiz", middleware.AuthMiddleware(db))
	{
		quiz.GET("/today", handler.QuizToday(db, time.Now))
		quiz.POST("/today/questions/:no/open", handler.QuizOpen(db, time.Now))
		quiz.POST("/today/questions/:no/answer", handler.QuizAnswer(db, time.Now))
		quiz.GET("/today/ranking", handler.QuizRanking(db, time.Now))
	}
	worldcup := r.Group("/api/v1/worldcup", middleware.AuthMiddleware(db))
	{
		worldcup.GET("/themes", handler.WorldcupThemes(db))
		worldcup.POST("/plays/:id/finish", handler.WorldcupFinish(db, time.Now))
		worldcup.POST("/:theme/start", handler.WorldcupStart(db))
	}

	playlists := r.Group("/api/v1/playlists")
	{
		playlists.GET("/weekly", handler.WeeklyPlaylists(db, time.Now))
		playlists.GET("/weekly/:id", handler.WeeklyPlaylist(db, time.Now))
	}

	konos := r.Group("/api/v1/konos")
	{
		konos.GET("", handler.KonoList(db))
		konos.GET("/songs", middleware.AuthMiddleware(db), handler.KonoSongs(db))
		konos.PUT("/songs", middleware.AuthMiddleware(db), handler.PutKonoSong(db))
		konos.POST("/songs/pick", middleware.AuthMiddleware(db), handler.PickKonoSong(db, firebaseApp))
		konos.GET("/:konoId", handler.KonoDetail(db, rdb, handler.KakaoPlaceLookup("https://dapi.kakao.com", conf.AuthConfigInstance.KAKAO_LOCAL_API_KEY)))
		konos.GET("/:konoId/rating", middleware.AuthMiddleware(db), handler.KonoMyRating(db))
		konos.PUT("/:konoId/rating", middleware.AuthMiddleware(db), handler.KonoRate(db))
	}

	recommendV2 := r.Group("/api/v2/recommend")
	{
		recommendV2.GET("recommendation/ai", middleware.AuthMiddleware(db), handler.GetRecommendationV2(db, rdb))
		recommendV2.GET("recommendation/:pageId", middleware.AuthMiddleware(db), handler.GetRecommendationV2(db, rdb))
		recommendV2.POST("/refresh", middleware.AuthMiddleware(db), handler.RefreshRecommendationV2(db, rdb))
		recommendV2.POST("/recommendation/functionCallingWithTypes", middleware.AuthMiddleware(db), handler.FunctionCallingWithTypesRecommedation(db, rdb, aiDeps))
		recommendV2.POST("/recommendation/ai-bonus", middleware.AuthMiddleware(db), handler.AiBonus(rdb))
		recommendV2.GET("/recommendation/searchLog", middleware.AuthMiddleware(db), handler.GetSearchResultsForLLMV2(db))
		recommendV2.PUT("/recommendation/searchLog/:logId/feedback", middleware.AuthMiddleware(db), handler.AiFeedback(db))
	}

	tagsV4 := r.Group("/api/v4/tags")
	{
		tagsV4.GET("", handler.ListTagsV4())
	}

	member := r.Group("/api/v1/member")
	{
		member.POST("/reissue", handler.Reissue(rdb, db))
		member.GET("", middleware.AuthMiddleware(db), handler.GetMemberInfo(db))
		member.POST("/withdraw", middleware.AuthMiddleware(db), handler.Withdraw(db, rdb, handler.FirebaseDeleteEmailUser(firebaseApp)))
		member.POST("/logout", middleware.AuthMiddleware(db), handler.Logout(db, rdb))
		member.PUT("/lang", middleware.AuthMiddleware(db), handler.PutMemberLang(db))
		member.PATCH("/nickname", middleware.AuthMiddleware(db), handler.UpdateNickname(db))
		member.GET("/preference", middleware.AuthMiddleware(db), handler.GetMemberPreference(db))
		member.PUT("/preference", middleware.AuthMiddleware(db), handler.PutMemberPreference(db))
		member.GET("/marketing-consent", middleware.AuthMiddleware(db), handler.GetMarketingConsent(db))
		member.PUT("/marketing-consent", middleware.AuthMiddleware(db), handler.PutMarketingConsent(db))
		member.GET("/location-consent", middleware.AuthMiddleware(db), handler.GetLocationConsent(db))
		member.PUT("/location-consent", middleware.AuthMiddleware(db), handler.PutLocationConsent(db))
	}

	memberV2 := r.Group("/api/v2/member")
	{
		memberV2.POST("/login", handler.LoginV2(rdb, db))
		memberV2.POST("/login/extra", middleware.AuthMiddleware(db), handler.LoginV2ExtraInfoRequired(db))
	}

	// 태그 엔드포인트 설정
	keep := r.Group("/api/v1/keep")
	{
		keep.GET("", middleware.AuthMiddleware(db), handler.GetSongsFromKeep(db))
		keep.POST("", middleware.AuthMiddleware(db), handler.AddSongsToKeep(db))
		keep.DELETE("", middleware.AuthMiddleware(db), handler.DeleteSongsFromKeep(db))
		keep.GET("/story", middleware.AuthMiddleware(db), handler.GetKeepForStory(db))
		keep.POST("/:keepListId/like", middleware.AuthMiddleware(db), handler.KeepListLike(db))
		keep.GET("/:keepListId", middleware.AuthMiddleware(db), handler.GetSongsFromKeepInStory(db))
		keep.POST("/:keepListId/subscribe", middleware.AuthMiddleware(db), handler.SubscribeKeep(db))
		keep.GET("/subscribe", middleware.AuthMiddleware(db), handler.GetSubscribedKeeps(db))
	}

	keepV2 := r.Group("/api/v2/keep")
	{
		keepV2.GET("", middleware.AuthMiddleware(db), handler.GetSongsFromPlaylistV2(db))
	}

	keepLists := r.Group("/api/v1/keep-lists")
	{
		keepLists.GET("", middleware.AuthMiddleware(db), handler.ListKeepLists(db))
		keepLists.POST("", middleware.AuthMiddleware(db), handler.CreateKeepList(db))
		keepLists.GET("/slots", middleware.AuthMiddleware(db), handler.GetKeepListSlots(db))
		keepLists.GET("/public", middleware.AuthMiddleware(db), handler.BrowsePublicKeepLists(db))
		keepLists.GET("/public/:keepListId/songs", middleware.AuthMiddleware(db), handler.GetPublicKeepListSongs(db))
		keepLists.POST("/public/:keepListId/report", middleware.AuthMiddleware(db), handler.ReportPublicKeepList(db))
		keepLists.PATCH("/:keepListId", middleware.AuthMiddleware(db), handler.RenameKeepList(db))
		keepLists.DELETE("/:keepListId", middleware.AuthMiddleware(db), handler.DeleteKeepList(db))
		keepLists.GET("/:keepListId/songs", middleware.AuthMiddleware(db), handler.GetKeepListSongs(db))
		keepLists.POST("/:keepListId/songs", middleware.AuthMiddleware(db), handler.AddKeepListSongs(db))
		keepLists.DELETE("/:keepListId/songs", middleware.AuthMiddleware(db), handler.RemoveKeepListSongs(db))
		keepLists.GET("/:keepListId/recommend", middleware.AuthMiddleware(db), handler.KeepListRecommend(db, aiDeps))
	}

	rooms := r.Group("/api/v1/rooms", middleware.AuthMiddleware(db))
	{
		rooms.POST("", handler.RoomOpen(db, time.Now))
		rooms.GET("/mine", handler.RoomMine(db, time.Now))
	}
	// 코노 방 화면. 게이트웨이가 /api만 넘기므로 /api 아래에 둔다. 로그인 없음.
	room := r.Group("/api/room/:code")
	{
		room.GET("", handler.RoomPage(db, rdb, time.Now))
		room.GET("/app", handler.RoomStore(db))
		room.GET("/state", handler.RoomStateGet(db, rdb, time.Now))
		room.POST("/join", handler.RoomJoin(db, rdb, time.Now))
		room.POST("/act", handler.RoomAct(db, rdb, time.Now))
		room.POST("/songs", handler.RoomSongs(db, rdb, time.Now))
	}

	handler.SingRoutes(r, db, rdb, time.Now) // 외국인용 웹 화면. 로그인 없음

	r.GET("/api/v1/explore", middleware.AuthMiddleware(db), handler.Explore(db, aiDeps))
	r.GET("/api/v1/pick", middleware.AuthMiddleware(db), handler.Pick(db))

	r.GET("/api/v1/me/card", middleware.AuthMiddleware(db), handler.MyCard(db, rdb, aiDeps.Gemini, time.Now))

	// 노래 상세
	songs := r.Group("/api/v1/songs")
	{
		songs.GET("/:songId/keep-lists", middleware.AuthMiddleware(db), handler.SongKeepLists(db))
		songs.GET("/:songId", middleware.AuthMiddleware(db), handler.GetSongInfo(db))
		songs.GET("/unknown", middleware.AuthMiddleware(db), handler.ListUnknown(db))
		songs.GET("/sung", middleware.AuthMiddleware(db), handler.ListSung(db))
		songs.POST("/sung", middleware.AuthMiddleware(db), handler.AddSung(db))
		songs.POST("/names", middleware.AuthMiddleware(db), handler.SongForeignNames(db))
		songs.DELETE("/sung/:sungId", middleware.AuthMiddleware(db), handler.DeleteSung(db))
		songs.PUT("/:songId/my-key", middleware.AuthMiddleware(db), handler.PutMyKey(db))
		songs.POST("/:songId/unknown", middleware.AuthMiddleware(db), handler.MarkUnknown(db))
		songs.DELETE("/:songId/unknown", middleware.AuthMiddleware(db), handler.UnmarkUnknown(db))
		songs.POST("/:songId/sing", middleware.AuthMiddleware(db), handler.SingSong(db))
		songs.DELETE("/:songId/sing", middleware.AuthMiddleware(db), handler.UnsingSong(db))
		songs.GET("/:songId/reviews", middleware.AuthMiddleware(db), handler.GetSongReview(db))
		songs.PUT("/:songId/reviews", middleware.AuthMiddleware(db), handler.PutSongReview(db))
		songs.DELETE("/:songId/reviews", middleware.AuthMiddleware(db), handler.DeleteSongReview(db))
		songs.GET("/:songId/related", middleware.AuthMiddleware(db), handler.RelatedSong(db, aiDeps))
		songs.GET("/new", middleware.AuthMiddleware(db), handler.ListNewSongs(db))
		songs.GET("/starter", middleware.AuthMiddleware(db), handler.StarterSongs(db))
	}

	songsV2 := r.Group("/api/v2/songs")
	{
		songsV2.GET("/:songId/related", middleware.AuthMiddleware(db), handler.RelatedSong(db, aiDeps))
	}

	// 노래 리뷰 선택지 추가/조회
	songReviewOptions := r.Group("/api/v1/song-review-options")
	{
		songReviewOptions.GET("", handler.ListSongReviewOptions(db))
		songReviewOptions.POST("", admin, handler.AddSongReviewOption(db))
	}

	comment := r.Group("/api/v1/comment")
	{
		comment.POST("", middleware.AuthMiddleware(db), handler.CommentOnSong(db, firebaseApp))
		comment.GET("/:songId", middleware.AuthMiddleware(db), handler.GetCommentOnSong(db))
		comment.POST("/report", middleware.AuthMiddleware(db), handler.ReportComment(db))
		comment.GET("/recomment/:commentId", middleware.AuthMiddleware(db), handler.GetReCommentOnSong(db))
		comment.POST("/:commentId/like", middleware.AuthMiddleware(db), handler.LikeComment(db, firebaseApp))
		comment.GET("/latest", middleware.AuthMiddleware(db), handler.GetLatestComments(db))
		comment.DELETE("/:commentId", middleware.AuthMiddleware(db), handler.DeleteComment(db))
	}

	blacklist := r.Group("/api/v1/blacklist")
	{
		blacklist.POST("", middleware.AuthMiddleware(db), handler.AddBlacklist(db))
		blacklist.DELETE("", middleware.AuthMiddleware(db), handler.DeleteBlacklist(db))
		blacklist.GET("", middleware.AuthMiddleware(db), handler.GetBlacklist(db))
	}

	chartV1 := r.Group("/api/v1/chart")
	{
		chartV1.GET("", middleware.AuthMiddleware(db), handler.GetChart(rdb))
	}

	chartV2 := r.Group("/api/v2/chart")
	{
		chartV2.GET("", middleware.AuthMiddleware(db), handler.GetChartV2(rdb))
	}

	searchV2 := r.Group("/api/v2/search")
	{
		searchV2.GET("/:searchKeyword", middleware.AuthMiddleware(db), handler.SearchSongsV2(db))
		searchV2.GET("/artist-name", middleware.AuthMiddleware(db), handler.SearchSongsByAristV2(db))
		searchV2.GET("/song-name", middleware.AuthMiddleware(db), handler.SearchSongsBySongNameV2(db))
		searchV2.GET("/song-number", middleware.AuthMiddleware(db), handler.SearchSongsBySongNumberV2(db))
	}

	post := r.Group("/api/v1/posts")
	{
		post.POST("", middleware.AuthMiddleware(db), handler.CreatePost(db))
		post.GET("", middleware.AuthMiddleware(db), handler.ListPosts(db))
		post.GET("/:postId", middleware.AuthMiddleware(db), handler.GetPost(db))
		post.DELETE("/:postId", middleware.AuthMiddleware(db), handler.DeletePost(db))
		post.POST("/:postId/reports", middleware.AuthMiddleware(db), handler.ReportPost(db))
		post.POST("/:postId/likes", middleware.AuthMiddleware(db), handler.LikePost(db, firebaseApp))
		post.GET("/:postId/comments", middleware.AuthMiddleware(db), handler.GetCommentOnPost(db))
	}

	postComment := r.Group("/api/v1/posts/comments")
	{
		postComment.POST("", middleware.AuthMiddleware(db), handler.CommentOnPost(db, firebaseApp))
		postComment.GET("/:postCommentId/recomments", middleware.AuthMiddleware(db), handler.GetReCommentOnPost(db))
		postComment.POST("/report", middleware.AuthMiddleware(db), handler.ReportPostComment(db))
		postComment.POST("/:postCommentId/like", middleware.AuthMiddleware(db), handler.LikePostComment(db, firebaseApp))
		postComment.DELETE("/:postCommentId", middleware.AuthMiddleware(db), handler.DeletePostComment(db))
	}

	recent := r.Group("/api/v1/recent")
	{
		recent.GET("/search", handler.GetLatestSearchApi(db))
		recent.GET("/keep", handler.GetRecentKeepSongs(db))
		recent.GET("/comment", handler.GetRecentCommentsongs(db))
	}

	notification := r.Group("/api/v1/notifications")
	{
		notification.POST("/announcements", admin, handler.SendAnnouncement(db, firebaseApp))
		notification.GET("/my", middleware.AuthMiddleware(db), handler.ListNotifications(db))
		notification.POST("/test", admin, handler.TestNotification(db, firebaseApp))
	}

	// 스웨거 설정
	r.GET("/swagger/*any", ginSwagger.WrapHandler(swaggerFiles.Handler))

	// 404 에러
	r.NoRoute(func(c *gin.Context) {
		c.JSON(http.StatusNotFound, gin.H{"message": "error - invalid api"})
	})

	return r
}
