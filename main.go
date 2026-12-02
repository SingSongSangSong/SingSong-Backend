package main

import (
	"SingSong-Server/conf"
	_ "SingSong-Server/docs"
	"SingSong-Server/internal/handler"
	"SingSong-Server/router"
	"context"
	"database/sql"
	firebase "firebase.google.com/go/v4"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/milvus-io/milvus-sdk-go/v2/client"
	"github.com/pinecone-io/go-pinecone/pinecone"
	"github.com/redis/go-redis/v9"
	"github.com/sirupsen/logrus"
	"github.com/volatiletech/sqlboiler/v4/boil"
	"log"
	"log/slog"
	"net/http"
	_ "net/http/pprof"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // distroless에는 zoneinfo가 없다
)

// main.go 상단 어딘가에 선언 (main 밖)
type otelLogWriter struct {
	logger *slog.Logger
}

func (w *otelLogWriter) Write(p []byte) (n int, err error) {
	w.logger.Info(string(p), "message", string(p))
	return len(p), nil
}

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
	// Instantiate a new slog logger
	ctx := context.Background()

	//otelShutdown, err := conf.SetupOTelSDK(ctx)
	//if err != nil {
	//	return
	//}
	//// Handle shutdown properly so nothing leaks.
	//defer func() {
	//	err = errors.Join(err, otelShutdown(context.Background()))
	//}()

	//logger := otelslog.NewLogger("Singsong")
	//logger.Info("Hello from OpenTelemetry logs!", "orderID", 12345)

	var db *sql.DB
	var rdb *redis.Client
	var idxConnection *pinecone.IndexConnection
	var milvusClient client.Client
	var s3Client *s3.Client
	var firebaseApp *firebase.App

	conf.SetupConfig(ctx, &db, &rdb, &idxConnection, &milvusClient, &firebaseApp, &s3Client)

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

	if conf.Env != conf.LocalMode && conf.AuthConfigInstance.SECRET_KEY == "" {
		log.Fatal("SECRET_KEY is empty: refusing to start (JWTs would be forgeable)")
	}

	var off []string
	if conf.GrpcConfigInstance.Addr == "" {
		off = append(off, "GRPC_ADDR empty: AI endpoints return empty")
	}
	if idxConnection == nil {
		off = append(off, "pinecone off: home/refresh use tag columns")
	}
	if milvusClient == nil {
		off = append(off, "milvus off")
	}
	if firebaseApp == nil {
		off = append(off, "firebase off: push skipped")
	}
	log.Printf("disabled deps: %v", off)

	// GIN 로그를 OTel 로그로 redirect
	//gin.DefaultWriter = io.MultiWriter(&otelLogWriter{logger: logger}, os.Stdout, boil.DebugWriter)
	//gin.DefaultErrorWriter = io.MultiWriter(&otelLogWriter{logger: logger}, os.Stderr, boil.DebugWriter)

	r := router.SetupRouter(db, rdb, idxConnection, &milvusClient, firebaseApp, s3Client)
	log.Println("router setup complete")

	pprofServer := &http.Server{
		Addr: "0.0.0.0:6060",
	}

	// pprof 서버 실행
	go func() {
		if err1 := pprofServer.ListenAndServe(); err1 != nil && err1 != http.ErrServerClosed {
			log.Fatalf("pprof listen: %s\n", err1)
		}
	}()

	// 메인 서버 실행
	//srv := &http.Server{
	//	Addr:    ":8080",
	//	Handler: otelhttp.NewHandler(r.Handler(), "singsong-server"),
	//}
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
