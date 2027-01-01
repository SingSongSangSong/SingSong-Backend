package conf

import (
	"context"
	"database/sql"
	firebase "firebase.google.com/go/v4"
	"fmt"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/joho/godotenv"
	"github.com/redis/go-redis/v9"
	"log"
	"os"
	"strconv"
	"strings"
)

type NotificationConfig struct {
	DeepLinkBase string
}

type SentryConfig struct {
	Dsn string
}

type AuthConfig struct {
	SECRET_KEY                   string
	ADMIN_TOKEN                  string // 관리용 쓰기 API(X-Admin-Token). 비어 있으면 그 API들은 늘 403
	KAKAO_REST_API_KEY           string // 실제로는 네이티브 앱 키: 로그인 id_token의 aud 검사용
	KAKAO_LOCAL_API_KEY          string // 카카오 REST API 키: 코노 장소 검색(Kakao Local)용. 비어 있으면 전화번호·링크 없이 응답
	KAKAO_ISSUER                 string
	APPLE_CLIENT_ID              string
	APPLE_ISSUER                 string
	GOOGLE_CLIENT_IDS            string
	FIREBASE_PROJECT_ID          string // 이메일 로그인 토큰의 발급자·대상. 비어 있으면 이메일 로그인 거부
	JWT_ISSUER                   string
	JWT_ACCESS_VALIDITY_SECONDS  string
	JWT_REFRESH_VALIDITY_SECONDS string
}

const (
	LocalMode      = "local"
	TestMode       = "test"
	ProductionMode = "prod"
)

var (
	AuthConfigInstance         *AuthConfig
	Env                        string
	NotificationConfigInstance *NotificationConfig
	SentryConfigInstance       *SentryConfig
)

func init() {
	Env = os.Getenv("SERVER_MODE")
	if Env == "" {
		Env = LocalMode // default: local mode
	}

	// 만약 dev면 .env 파일 로드 시도
	if Env == LocalMode {
		log.Println("current environment is local, start to load .env file.")
		err := godotenv.Load(".env")
		if err != nil {
			log.Printf("Error loading .env file during auth configuration.")
		}
	} else if Env == TestMode {
		log.Println("Running in testing mode, skip .env file loading.")
	} else {
		log.Println("Running in production mode, skip .env file loading.")
	}

	NotificationConfigInstance = &NotificationConfig{
		DeepLinkBase: os.Getenv("DEEP_LINK_BASE"),
	}

	AuthConfigInstance = &AuthConfig{
		SECRET_KEY:                   os.Getenv("SECRET_KEY"),
		ADMIN_TOKEN:                  os.Getenv("ADMIN_TOKEN"),
		KAKAO_REST_API_KEY:           os.Getenv("KAKAO_REST_API_KEY"),
		KAKAO_LOCAL_API_KEY:          os.Getenv("KAKAO_LOCAL_API_KEY"),
		KAKAO_ISSUER:                 os.Getenv("KAKAO_ISSUER"),
		APPLE_CLIENT_ID:              os.Getenv("APPLE_CLIENT_ID"),
		APPLE_ISSUER:                 os.Getenv("APPLE_ISSUER"),
		GOOGLE_CLIENT_IDS:            os.Getenv("GOOGLE_CLIENT_IDS"),
		FIREBASE_PROJECT_ID:          os.Getenv("FIREBASE_PROJECT_ID"),
		JWT_ISSUER:                   os.Getenv("JWT_ISSUER"),
		JWT_ACCESS_VALIDITY_SECONDS:  os.Getenv("JWT_ACCESS_VALIDITY_SECONDS"),
		JWT_REFRESH_VALIDITY_SECONDS: os.Getenv("JWT_REFRESH_VALIDITY_SECONDS"),
	}

	SentryConfigInstance = &SentryConfig{
		Dsn: os.Getenv("SENTRY_DSN"),
	}
}

// PostgresDSN builds a libpq key=value DSN from DB_* env vars.
func PostgresDSN() string {
	q := func(v string) string {
		return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(v) + "'"
	}
	sslmode := os.Getenv("DB_SSLMODE")
	if sslmode == "" {
		sslmode = "disable"
	}
	return fmt.Sprintf("host=%s port=%s user=%s password=%s dbname=%s sslmode=%s timezone=Asia/Seoul",
		q(os.Getenv("DB_HOST")), q(os.Getenv("DB_PORT")), q(os.Getenv("DB_USER")), q(os.Getenv("DB_PASSWORD")), q(os.Getenv("DB_NAME")), q(sslmode))
}

// RedisDB reads REDIS_DB; missing or non-numeric means 0.
func RedisDB() int {
	n, _ := strconv.Atoi(os.Getenv("REDIS_DB"))
	return n
}

func SetupConfig(ctx context.Context, db **sql.DB, rdb **redis.Client, firebaseApp **firebase.App) {
	var err error

	dsn := PostgresDSN()

	log.Printf("Connecting to PostgreSQL database at %s:%s with user %s", os.Getenv("DB_HOST"), os.Getenv("DB_PORT"), os.Getenv("DB_USER"))
	*db, err = sql.Open("pgx", dsn)
	if err != nil {
		log.Fatalf("PostgreSQL 연결 실패: %v", err)
	}

	log.Printf("Connected to PostgreSQL database at %s:%s with user %s", os.Getenv("DB_HOST"), os.Getenv("DB_PORT"), os.Getenv("DB_USER"))

	// Verify connection
	if err := (*db).Ping(); err != nil {
		log.Fatalf("PostgreSQL ping 실패: %v", err)
	}

	log.Printf("Trying to connect to Redis at %s:%s", os.Getenv("REDIS_ADDR"), os.Getenv("REDIS_PORT"))

	// 레디스
	*rdb = redis.NewClient(&redis.Options{
		Addr:     os.Getenv("REDIS_ADDR") + ":" + os.Getenv("REDIS_PORT"),
		Password: os.Getenv("REDIS_PASSWORD"), // no password set
		DB:       RedisDB(),
	})

	_, err = (*rdb).Ping(ctx).Result()
	if err != nil {
		log.Fatalf("Redis 연결 실패: %v", err)
	}

	// export 환경변수 추가했었다
	*firebaseApp, err = firebase.NewApp(ctx, nil)
	if err != nil {
		log.Printf("Failed to initialize firebase: %v", err)
	}
}
