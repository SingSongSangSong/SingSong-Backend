package main

import (
	"SingSong-Server/conf"
	_ "SingSong-Server/docs"
	"SingSong-Server/internal/airec"
	"SingSong-Server/internal/handler"
	"SingSong-Server/router"
	"context"
	"database/sql"
	firebase "firebase.google.com/go/v4"
	"github.com/redis/go-redis/v9"
	"github.com/sirupsen/logrus"
	"github.com/volatiletech/sqlboiler/v4/boil"
	"log"
	"net/http"
	_ "net/http/pprof"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"
	_ "time/tzdata" // distroless에는 zoneinfo가 없다
)

// @title           싱송생송 API
// @version         1.0
// @BasePath  /api
// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization
func main() {
	// 한국 표준시(KST)를 로드하여 전역으로 설정
	loc, err := time.LoadLocation("Asia/Seoul")
	if err != nil {
		log.Fatalf("Failed to load location: %v", err)
	}
	time.Local = loc // 서버 전역에서 KST로 처리
	logrus.SetFormatter(&logrus.JSONFormatter{})
	ctx := context.Background()

	var db *sql.DB
	var rdb *redis.Client
	var firebaseApp *firebase.App

	conf.SetupConfig(ctx, &db, &rdb, &firebaseApp)

	boil.SetDB(db)
	boil.DebugMode = conf.Env == conf.LocalMode

	// k8s CronJob: `server chart` — 차트를 한 번 계산해 Redis에 쓰고 종료한다.
	if len(os.Args) > 1 && os.Args[1] == "chart" {
		if err := handler.BuildChart(ctx, db, rdb, time.Now()); err != nil {
			log.Printf("chart job failed: %+v", err)
			os.Exit(1)
		}
		os.Exit(0)
	}

	// k8s CronJob: `server embed` — 바뀐 곡의 벡터를 하루 요청 예산만큼 만들고 종료한다.
	if len(os.Args) > 1 && os.Args[1] == "embed" {
		g := airec.NewGeminiFromEnv()
		if g == nil {
			log.Print("embed skipped: GEMINI_API_KEY is empty")
			os.Exit(0)
		}
		budget, _ := strconv.Atoi(os.Getenv("EMBED_DAILY_REQUESTS"))
		if budget <= 0 {
			budget = 100
		}
		log.Printf("embed start: budget=%d requests, pause=%s", budget, airec.ConfigureEmbedPause(os.Getenv("EMBED_PAUSE")))
		n, err := airec.RunEmbed(ctx, db, g, budget)
		if err != nil {
			log.Printf("embed failed after %d songs: %v", n, err)
			os.Exit(1)
		}
		log.Printf("embed done: %d songs", n)
		os.Exit(0)
	}

	// k8s CronJob: `server push newsong|peer [--dry-run]` — 재방문 푸시를 한 번 보내고 종료한다.
	if len(os.Args) > 1 && os.Args[1] == "push" {
		os.Exit(handler.RunPushCommand(ctx, db, rdb, handler.FirebasePushSend(firebaseApp), os.Args[2:], time.Now()))
	}

	if conf.Env != conf.LocalMode && conf.AuthConfigInstance.SECRET_KEY == "" {
		log.Fatal("SECRET_KEY is empty: refusing to start (JWTs would be forgeable)")
	}

	var off []string
	if firebaseApp == nil {
		off = append(off, "firebase off: push skipped")
	}
	if os.Getenv("GEMINI_API_KEY") == "" {
		off = append(off, "GEMINI_API_KEY empty: AI search uses keyword fallback")
	}
	log.Printf("disabled deps: %v", off)

	r := router.SetupRouter(db, rdb, firebaseApp)
	log.Println("router setup complete")

	pprofServer := &http.Server{
		Addr: "127.0.0.1:6060",
	}

	// pprof 서버 실행
	go func() {
		if err1 := pprofServer.ListenAndServe(); err1 != nil && err1 != http.ErrServerClosed {
			log.Fatalf("pprof listen: %s\n", err1)
		}
	}()

	// 메인 서버 실행
	srv := &http.Server{
		Addr:    ":8080",
		Handler: r,
	}

	go func() {
		log.Println("server about to listen on :8080")
		if err2 := srv.ListenAndServe(); err2 != nil && err2 != http.ErrServerClosed {
			log.Fatalf("listen: %s\n", err2)
		}
	}()

	// 7일 지난 코노 지도 노래를 한 시간마다 지운다. 파드마다 돌아도 결과는 같다.
	go func() {
		for ; ; time.Sleep(time.Hour) {
			if err := handler.PurgeKonoSongs(ctx, db); err != nil {
				log.Printf("kono song purge failed: %v", err)
			}
		}
	}()

	// Shutdown 처리
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	log.Println("Shutdown Server ...")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// graceful shutdown
	if err := srv.Shutdown(ctx); err != nil {
		log.Fatal("Server Shutdown:", err)
	}
	if err := pprofServer.Shutdown(ctx); err != nil {
		log.Fatal("pprof Shutdown:", err)
	}
}
