package conf

import (
	"context"
	"database/sql"
	"errors"
	firebase "firebase.google.com/go/v4"
	"fmt"
	"github.com/XSAM/otelsql"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/joho/godotenv"
	"github.com/milvus-io/milvus-sdk-go/v2/client"
	"github.com/pinecone-io/go-pinecone/pinecone"
	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/contrib/instrumentation/runtime"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/log/global"
	"go.opentelemetry.io/otel/propagation"
	otelLog "go.opentelemetry.io/otel/sdk/log"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	"go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.30.0"
	"log"
	"os"
	"strconv"
	"strings"
	"time"
)

type GrpcConfig struct {
	Addr string
}

type AWSConfig struct {
	S3BucketName string
}

type NotificationConfig struct {
	DeepLinkBase string
}

type SentryConfig struct {
	Dsn string
}

type AuthConfig struct {
	SECRET_KEY                   string
	ADMIN_TOKEN                  string // 관리용 쓰기 API(X-Admin-Token). 비어 있으면 그 API들은 늘 403
	KAKAO_REST_API_KEY           string
	KAKAO_ISSUER                 string
	APPLE_CLIENT_ID              string
	APPLE_ISSUER                 string
	JWT_ISSUER                   string
	JWT_ACCESS_VALIDITY_SECONDS  string
	JWT_REFRESH_VALIDITY_SECONDS string
}

type VectorDBConfig struct {
	MILVUS_HOST        string
	MILVUS_PORT        string
	MILVUS_DIMENSION   int
	COLLECTION_NAME    string
	PINECONE_DIMENSION int
}

const (
	LocalMode      = "local"
	TestMode       = "test"
	ProductionMode = "prod"
)

var (
	AuthConfigInstance         *AuthConfig
	VectorDBConfigInstance     *VectorDBConfig
	GrpcConfigInstance         *GrpcConfig
	Env                        string
	AWSConfigInstance          *AWSConfig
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

	AWSConfigInstance = &AWSConfig{S3BucketName: os.Getenv("S3_BUCKET_NAME")}
	NotificationConfigInstance = &NotificationConfig{
		DeepLinkBase: os.Getenv("DEEP_LINK_BASE"),
	}

	AuthConfigInstance = &AuthConfig{
		SECRET_KEY:                   os.Getenv("SECRET_KEY"),
		ADMIN_TOKEN:                  os.Getenv("ADMIN_TOKEN"),
		KAKAO_REST_API_KEY:           os.Getenv("KAKAO_REST_API_KEY"),
		KAKAO_ISSUER:                 os.Getenv("KAKAO_ISSUER"),
		APPLE_CLIENT_ID:              os.Getenv("APPLE_CLIENT_ID"),
		APPLE_ISSUER:                 os.Getenv("APPLE_ISSUER"),
		JWT_ISSUER:                   os.Getenv("JWT_ISSUER"),
		JWT_ACCESS_VALIDITY_SECONDS:  os.Getenv("JWT_ACCESS_VALIDITY_SECONDS"),
		JWT_REFRESH_VALIDITY_SECONDS: os.Getenv("JWT_REFRESH_VALIDITY_SECONDS"),
	}

	dimension, _ := strconv.Atoi(os.Getenv("MILVUS_DIMENSION")) // 미설정이면 0

	VectorDBConfigInstance = &VectorDBConfig{
		MILVUS_HOST:        os.Getenv("MILVUS_HOST"),
		MILVUS_PORT:        os.Getenv("MILVUS_PORT"),
		MILVUS_DIMENSION:   dimension,
		COLLECTION_NAME:    os.Getenv("MILVUS_COLLECTION_NAME"),
		PINECONE_DIMENSION: 548,
	}

	GrpcConfigInstance = &GrpcConfig{
		Addr: func() string {
			if addr := os.Getenv("GRPC_ADDR"); addr != "" {
				return addr
			}
			return "" // 빈 값 = AI 서버 없음
		}(),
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

func SetupConfig(ctx context.Context, db **sql.DB, rdb **redis.Client, idxConnection **pinecone.IndexConnection, milvusClient *client.Client, firebaseApp **firebase.App, s3Client **s3.Client) {
	var err error

	dsn := PostgresDSN()

	// OpenTelemetry attributes for the database connection
	attrs := []attribute.KeyValue{
		semconv.DBSystemNamePostgreSQL,
		semconv.DBNamespace(os.Getenv("DB_NAME")),
		semconv.DBClientConnectionPoolName("main-pool"),
	}

	log.Printf("Connecting to PostgreSQL database at %s:%s with user %s", os.Getenv("DB_HOST"), os.Getenv("DB_PORT"), os.Getenv("DB_USER"))
	// Open DB with OpenTelemetry instrumentation
	*db, err = otelsql.Open("pgx", dsn,
		otelsql.WithAttributes(attrs...),
		otelsql.WithSpanOptions(otelsql.SpanOptions{
			Ping:           true,
			RowsNext:       true,
			DisableErrSkip: true,
		}),
		otelsql.WithTracerProvider(otel.GetTracerProvider()),
		otelsql.WithMeterProvider(otel.GetMeterProvider()),
	)
	if err != nil {
		log.Fatalf("PostgreSQL 연결 실패: %v", err)
	}

	log.Printf("Connected to PostgreSQL database at %s:%s with user %s", os.Getenv("DB_HOST"), os.Getenv("DB_PORT"), os.Getenv("DB_USER"))
	log.Printf("Registering DB stats metrics for PostgreSQL database at %s:%s with user %s", os.Getenv("DB_HOST"), os.Getenv("DB_PORT"), os.Getenv("DB_USER"))
	// Register DB stats to meter
	err = otelsql.RegisterDBStatsMetrics(*db, otelsql.WithAttributes(attrs...))
	if err != nil {
		log.Fatalf("PostgreSQL metrics 등록 실패: %v", err)
	}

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

	// Milvus 연결
	//*milvusClient, err = client.NewClient(ctx, client.Config{Address: os.Getenv("MILVUS_HOST") + ":" + os.Getenv("MILVUS_PORT")})
	//if err != nil {
	//	log.Printf("Milvus 연결 실패: %v. 계속 진행합니다.", err)
	//	// 연결 실패 시 nil 클라이언트를 반환하거나 처리할 수 있음
	//	milvusClient = nil
	//} else {
	//	log.Println("Milvus 연결 성공!")
	//}
	milvusClient = nil

	// Pinecone 연결
	//pineconeApiKey := os.Getenv("PINECONE_API_KEY")
	//if pineconeApiKey == "" {
	//	log.Printf("Pinecone api key 없음")
	//}
	//
	//client, err := pinecone.NewClient(pinecone.NewClientParams{ApiKey: pineconeApiKey})
	//if err != nil {
	//	log.Printf("Pinecone 실패: %v", err)
	//}
	//
	//idx, err := client.DescribeIndex(ctx, os.Getenv("PINECONE_INDEX"))
	//if err != nil {
	//	log.Printf("Failed to describe index \"%s\". Error:%s", idx.Name, err)
	//}
	//
	//*idxConnection, err = client.Index(idx.Host)
	//if err != nil {
	//	log.Printf("Failed to create IndexConnection for Host: %v. Error: %v", idx.Host, err)
	//}
	//
	//cfg, err := config.LoadDefaultConfig(context.TODO())
	//if err != nil {
	//	log.Printf("failed to load configuration, %v", err)
	//}
	//*s3Client = s3.NewFromConfig(cfg)
	idxConnection = nil
	s3Client = nil

	// export 환경변수 추가했었다
	*firebaseApp, err = firebase.NewApp(ctx, nil)
	if err != nil {
		log.Printf("Failed to initialize firebase: %v", err)
	}
}

// SetupOTelSDK bootstraps the OpenTelemetry pipeline.
// If it does not return an error, make sure to call shutdown for proper cleanup.
// setupOTelSDK bootstraps the OpenTelemetry pipeline.
// If it does not return an error, make sure to call shutdown for proper cleanup.
func SetupOTelSDK(ctx context.Context) (shutdown func(context.Context) error, err error) {
	var shutdownFuncs []func(context.Context) error

	// shutdown calls cleanup functions registered via shutdownFuncs.
	// The errors from the calls are joined.
	// Each registered cleanup will be invoked once.
	shutdown = func(ctx context.Context) error {
		var err error
		for _, fn := range shutdownFuncs {
			err = errors.Join(err, fn(ctx))
		}
		shutdownFuncs = nil
		return err
	}

	// handleErr calls shutdown for cleanup and makes sure that all errors are returned.
	handleErr := func(inErr error) {
		err = errors.Join(inErr, shutdown(ctx))
	}

	prop := propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	)
	otel.SetTextMapPropagator(prop)

	traceExporter, err := otlptrace.New(ctx, otlptracehttp.NewClient())
	if err != nil {
		return nil, err
	}

	tracerProvider := trace.NewTracerProvider(trace.WithBatcher(traceExporter))
	if err != nil {
		handleErr(err)
		return
	}
	shutdownFuncs = append(shutdownFuncs, tracerProvider.Shutdown)
	otel.SetTracerProvider(tracerProvider)

	metricExporter, err := otlpmetrichttp.New(ctx)
	if err != nil {
		return nil, err
	}

	meterProvider := metric.NewMeterProvider(metric.WithReader(metric.NewPeriodicReader(metricExporter)))
	if err != nil {
		handleErr(err)
		return
	}
	shutdownFuncs = append(shutdownFuncs, meterProvider.Shutdown)
	otel.SetMeterProvider(meterProvider)

	// Create resource.
	res := newResource()
	if err != nil {
		panic(err)
	}
	// Create a logger provider.
	// You can pass this instance directly when creating bridges.
	loggerProvider, err := newLoggerProvider(ctx, res)
	if err != nil {
		panic(err)
	}
	shutdownFuncs = append(shutdownFuncs, loggerProvider.Shutdown)
	global.SetLoggerProvider(loggerProvider)

	err = runtime.Start(runtime.WithMinimumReadMemStatsInterval(time.Second))
	if err != nil {
		log.Fatal(err)
	}

	return
}

func newResource() *resource.Resource {
	return resource.NewWithAttributes(
		semconv.SchemaURL, // 이건 1.30.0에 맞춰짐
		semconv.ServiceName("singsong"),
		semconv.ServiceVersion("0.1.0"),
	)
}

func newLoggerProvider(ctx context.Context, res *resource.Resource) (*otelLog.LoggerProvider, error) {
	exporter, err := otlploghttp.New(ctx)
	if err != nil {
		return nil, err
	}
	processor := otelLog.NewBatchProcessor(exporter)
	provider := otelLog.NewLoggerProvider(
		otelLog.WithResource(res),
		otelLog.WithProcessor(processor),
	)
	return provider, nil
}
