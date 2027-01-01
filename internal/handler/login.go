package handler

import (
	"SingSong-Server/conf"
	"SingSong-Server/internal/db/models"
	"crypto/rsa"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v4"
	"github.com/google/uuid"
	errors2 "github.com/pkg/errors"
	"github.com/redis/go-redis/v9"
	"github.com/volatiletech/null/v8"
	"github.com/volatiletech/sqlboiler/v4/boil"
	"io/ioutil"
	"log"
	"math/big"
	"math/rand"
	"net/http"
	"slices"
	"strings"
	"time"
)

const (
	//kakao
	KAKAO_PUBLIC_KEY_URL = "https://kauth.kakao.com/.well-known/jwks.json"
	KAKAO_PROVIDER       = "KAKAO_KEY"
	//apple
	APPLE_PUBLIC_KEY_URL = "https://appleid.apple.com/auth/keys"
	APPLE_PROVIDER       = "APPLE_KEY"
	//google
	GOOGLE_PUBLIC_KEY_URL = "https://www.googleapis.com/oauth2/v3/certs"
	GOOGLE_PROVIDER       = "GOOGLE_KEY"
	//email (Firebase Authentication)
	EMAIL_PUBLIC_KEY_URL = "https://www.googleapis.com/service_accounts/v1/jwk/securetoken@system.gserviceaccount.com"
	EMAIL_PROVIDER       = "EMAIL_KEY"
)

// 구글 ID 토큰의 발급자는 두 가지 표기로 온다
var GOOGLE_ISSUERS = []string{"https://accounts.google.com", "accounts.google.com"}

var (
	SECRET_KEY                   = conf.AuthConfigInstance.SECRET_KEY
	KAKAO_REST_API_KEY           = conf.AuthConfigInstance.KAKAO_REST_API_KEY
	KAKAO_ISSUER                 = conf.AuthConfigInstance.KAKAO_ISSUER
	APPLE_CLIENT_ID              = conf.AuthConfigInstance.APPLE_CLIENT_ID
	APPLE_ISSUER                 = conf.AuthConfigInstance.APPLE_ISSUER
	GOOGLE_CLIENT_IDS            = conf.AuthConfigInstance.GOOGLE_CLIENT_IDS // 쉼표 구분: 웹(안드로이드 토큰의 aud), iOS
	FIREBASE_PROJECT_ID          = conf.AuthConfigInstance.FIREBASE_PROJECT_ID
	JWT_ISSUER                   = conf.AuthConfigInstance.JWT_ISSUER
	JWT_ACCESS_VALIDITY_SECONDS  = conf.AuthConfigInstance.JWT_ACCESS_VALIDITY_SECONDS
	JWT_REFRESH_VALIDITY_SECONDS = conf.AuthConfigInstance.JWT_REFRESH_VALIDITY_SECONDS
)

type PublicKeyDto struct {
	Provider string `json:"provider"`
	Key      string `json:"key"`
}

// JsonWebKey struct definition
type JsonWebKey struct {
	Kid string `json:"kid"`
	Kty string `json:"kty"`
	Alg string `json:"alg"`
	Use string `json:"use"`
	N   string `json:"n"`
	E   string `json:"e"`
}

// Claims 구조체 정의 (필요에 따라 조정 가능)
type Claims struct {
	MemberId  int64  `json:"memberId"`
	Email     string `json:"email"`
	Nickname  string `json:"nickname"`
	Gender    string `json:"gender"`
	BirthYear string `json:"birthYear"`
	Picture   string `json:"picture"`
	Provider  string `json:"provider"`
	// 애플은 글자 "true"로도 보내므로 bool로 받지 않는다
	EmailVerified any `json:"email_verified,omitempty"`
	Firebase      *struct {
		SignInProvider string `json:"sign_in_provider"`
	} `json:"firebase,omitempty"`
	jwt.StandardClaims
}

// 각 Key 구조체를 담을 구조체 정의
type KeyContainer struct {
	Keys []JsonWebKey `json:"keys"`
}

type LoginResponse struct {
	AccessToken  string `json:"accessToken"`
	RefreshToken string `json:"refreshToken"`
}

// 고유한 이메일 생성 함수
func generateUniqueEmail() string {
	newUUID, err := uuid.NewRandom()
	if err != nil {
		log.Fatalf("Failed to generate UUID: %v", err)
	}
	// UUID를 기반으로 이메일 생성
	return fmt.Sprintf("Anonymous+%s@anonymous.com", newUUID.String())
}

// GetUserEmailFromIdToken ID 토큰에서 사용자 이메일을 추출하는 함수
func GetUserEmailFromIdToken(c *gin.Context, redis *redis.Client, idToken string, provider string) (*Claims, error) {
	issuers, audiences, err := idTokenRule(provider)
	if err != nil {
		return nil, err
	}

	keys, err := GetPublicKeys(c, provider, redis)
	if err != nil {
		log.Printf("오류 발생 From GetPublicKeys: %v", err)
		return nil, errors2.Wrap(err, "최초 에러 발생 지점")
	}

	// idToken을 파싱하여 Header, Payload, Signature로 나누는 로직
	kid, err := getKidFromToken(idToken)
	if err != nil {
		log.Printf("오류 발생 From getKidFromToken: %v", err)
		return nil, errors2.Wrap(err, "최초 에러 발생 지점")
	}

	for _, key := range keys {
		if kid == key.Kid {
			publicKey, err := getRSAPublicKey(key)
			if err != nil {
				log.Printf("오류 발생 From getPayload: %v", err)
				return nil, errors2.Wrap(err, "최초 에러 발생 지점")
			}

			payload, err := validateSignature(idToken, publicKey, issuers, audiences)
			if err != nil {
				log.Printf("오류 발생 From validateSignature: %v", err)
				return nil, errors2.Wrap(err, "최초 에러 발생 지점")
			}
			if provider == EMAIL_PROVIDER && (payload.EmailVerified != true || payload.Firebase == nil || payload.Firebase.SignInProvider != "password") {
				return nil, errors2.Wrap(fmt.Errorf("인증되지 않은 이메일"), "최초 에러 발생 지점")
			}

			return payload, nil
		}
	}
	return nil, errors2.Wrap(fmt.Errorf("유효한 키를 찾을 수 없음"), "최초 에러 발생 지점")
}

// Redis에서 공개키 가져오기 함수
func GetPublicKeys(c *gin.Context, provider string, redis *redis.Client) ([]JsonWebKey, error) {
	response := redis.Get(c, provider)

	// redis에 공개키가 없는 경우에 public key url을 통해 가져와 저장한다
	if err := response.Err(); err != nil {
		log.Printf("오류 발생: %v", err)

		//provider에 따른 public key url 설정
		var publicKeyUrl string
		switch provider {
		case KAKAO_PROVIDER:
			publicKeyUrl = KAKAO_PUBLIC_KEY_URL
		case APPLE_PROVIDER:
			publicKeyUrl = APPLE_PUBLIC_KEY_URL
		case GOOGLE_PROVIDER:
			publicKeyUrl = GOOGLE_PUBLIC_KEY_URL
		case EMAIL_PROVIDER:
			publicKeyUrl = EMAIL_PUBLIC_KEY_URL
		}

		// 공개키 설정 함수 호출
		err = FetchPublicKeys(c, redis, publicKeyUrl, provider)
		if err != nil {
			log.Printf("GetKaKaoPublicKey 오류 발생: %v", err)
			return nil, errors2.Wrap(err, "최초 에러 발생 지점")
		}

		// 다시 시도하여 공개키 가져오기
		response = redis.Get(c, provider)
		if err := response.Err(); err != nil {
			log.Printf("오류 발생 (다시 시도 후): %v", err)
			return nil, errors2.Wrap(err, "최초 에러 발생 지점")
		}
	}

	publicKeyDto, err := parsePublicKeyDto(response.Val())
	if err != nil {
		log.Printf("오류 발생: %v", err)
		return nil, errors2.Wrap(err, "최초 에러 발생 지점")
	}

	// PublicKeyDto의 key 필드를 파싱하여 각 Key 구조체로 변환
	keys, err := parseKeysFromPublicKeyDto(publicKeyDto)
	if err != nil {
		log.Printf("오류 발생: %v", err)
		return nil, errors2.Wrap(err, "최초 에러 발생 지점")
	}

	return keys, nil
}

// 외부 api로부터 공개키 목록 조회해서 Redis에 저장
func FetchPublicKeys(c *gin.Context, redis *redis.Client, publicKeyUrl string, provider string) error {
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get(publicKeyUrl)
	if err != nil {
		log.Printf("HTTP 요청 오류: %v", err)
		return errors2.Wrap(err, "최초 에러 발생 지점")
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 300 {
		log.Printf("HTTP 응답 오류: 상태 코드 %d", resp.StatusCode)
		return errors2.Wrap(err, "최초 에러 발생 지점")
	}

	body, err := ioutil.ReadAll(resp.Body)
	if err != nil {
		log.Printf("응답 본문 읽기 오류: %v", err)
		return errors2.Wrap(err, "최초 에러 발생 지점")
	}

	// PublicKeyDto 구조체 생성
	publicKey := PublicKeyDto{
		Provider: provider,
		Key:      string(body),
	}

	// JSON으로 변환
	jsonData, err := json.Marshal(publicKey)
	if err != nil {
		log.Printf("JSON 마샬 오류: %v", err)
		return errors2.Wrap(err, "최초 에러 발생 지점")
	}

	// Redis에 저장
	ttl := 24 * time.Hour
	if provider == GOOGLE_PROVIDER || provider == EMAIL_PROVIDER {
		ttl = time.Hour // 구글은 키를 자주 돌린다: 오래 두면 새 kid를 못 찾는다
	}
	key := redis.Set(c, provider, jsonData, ttl)
	log.Println("데이터가 성공적으로 Redis에 저장되었습니다." + key.Val())

	return nil
}

// JSON 데이터를 파싱하여 PublicKeyDto 구조체로 변환
func parsePublicKeyDto(jsonData string) (*PublicKeyDto, error) {
	var publicKeyDto PublicKeyDto
	err := json.Unmarshal([]byte(jsonData), &publicKeyDto)
	if err != nil {
		return nil, errors2.Wrap(fmt.Errorf("JSON 언마샬 오류: %v", err), "최초 에러 발생 지점")
	}
	return &publicKeyDto, nil
}

// PublicKeyDto의 key 필드를 파싱하여 각 Key 구조체로 변환
func parseKeysFromPublicKeyDto(publicKeyDto *PublicKeyDto) ([]JsonWebKey, error) {
	var keyContainer KeyContainer
	err := json.Unmarshal([]byte(publicKeyDto.Key), &keyContainer)
	if err != nil {
		return nil, errors2.Wrap(fmt.Errorf("키 필드 JSON 언마샬 오류: %v", err), "최초 에러 발생 지점")
	}
	return keyContainer.Keys, nil
}

// JWT 토큰에서 kid 값을 추출하는 함수
func getKidFromToken(idToken string) (string, error) {
	token, _, err := new(jwt.Parser).ParseUnverified(idToken, jwt.MapClaims{})
	if err != nil {
		log.Printf("Error parsing kid from id token: %v\n", err)
		return "", errors2.Wrap(err, "최초 에러 발생 지점")
	}
	kid := token.Header["kid"].(string)
	return kid, nil
}

// RSA 공개 키 생성 함수
func getRSAPublicKey(selectedKey JsonWebKey) (*rsa.PublicKey, error) {
	if selectedKey.Kty != "RSA" {
		return nil, errors2.Wrap(fmt.Errorf("지원되지 않는 키 타입"), "최초 에러 발생 지점")
	}

	decodeM, err := base64UrlDecode(selectedKey.N)
	if err != nil {
		return nil, errors2.Wrap(err, "최초 에러 발생 지점")
	}

	decodeE, err := base64UrlDecode(selectedKey.E)
	if err != nil {
		return nil, errors2.Wrap(err, "최초 에러 발생 지점")
	}

	m := new(big.Int).SetBytes(decodeM)
	e := new(big.Int).SetBytes(decodeE).Int64()

	rsaPublicKey := &rsa.PublicKey{
		N: m,
		E: int(e),
	}

	return rsaPublicKey, nil
}

// Base64 URL 디코딩 함수
func base64UrlDecode(data string) ([]byte, error) {
	return base64.RawURLEncoding.DecodeString(data)
}

// JWT 서명 검증 함수
// idTokenRule provider별로 받아 줄 발급자·대상자 목록
func idTokenRule(provider string) (issuers, audiences []string, err error) {
	switch provider {
	case KAKAO_PROVIDER:
		return []string{KAKAO_ISSUER}, []string{KAKAO_REST_API_KEY}, nil
	case APPLE_PROVIDER:
		return []string{APPLE_ISSUER}, []string{APPLE_CLIENT_ID}, nil
	case GOOGLE_PROVIDER:
		for _, id := range strings.Split(GOOGLE_CLIENT_IDS, ",") {
			if id = strings.TrimSpace(id); id != "" {
				audiences = append(audiences, id)
			}
		}
		if len(audiences) == 0 {
			return nil, nil, errors2.Wrap(fmt.Errorf("구글 로그인 설정 없음(GOOGLE_CLIENT_IDS)"), "최초 에러 발생 지점")
		}
		return GOOGLE_ISSUERS, audiences, nil
	case EMAIL_PROVIDER:
		if FIREBASE_PROJECT_ID == "" {
			return nil, nil, errors2.Wrap(fmt.Errorf("이메일 로그인 설정 없음(FIREBASE_PROJECT_ID)"), "최초 에러 발생 지점")
		}
		return []string{"https://securetoken.google.com/" + FIREBASE_PROJECT_ID}, []string{FIREBASE_PROJECT_ID}, nil
	}
	return nil, nil, errors2.Wrap(fmt.Errorf("유효하지 않은 provider"), "최초 에러 발생 지점")
}

func validateSignature(idToken string, signingKey *rsa.PublicKey, issuers, audiences []string) (*Claims, error) {
	// 파서 설정
	token, err := jwt.ParseWithClaims(idToken, &Claims{}, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodRSA); !ok {
			return nil, errors2.Wrap(fmt.Errorf("지원되지 않는 서명 방식"), "최초 에러 발생 지점")
		}
		return signingKey, nil
	})

	if err != nil {
		var validationError *jwt.ValidationError
		if errors.As(err, &validationError) {
			switch validationError.Errors {
			case jwt.ValidationErrorMalformed:
				return nil, errors2.Wrap(fmt.Errorf("JWT가 올바르지 않음"), "최초 에러 발생 지점")
			case jwt.ValidationErrorSignatureInvalid:
				return nil, errors2.Wrap(fmt.Errorf("서명이 유효하지 않음"), "최초 에러 발생 지점")
			case jwt.ValidationErrorExpired:
				return nil, errors2.Wrap(fmt.Errorf("JWT가 만료됨"), "최초 에러 발생 지점")
			case jwt.ValidationErrorClaimsInvalid:
				return nil, errors2.Wrap(fmt.Errorf("클레임이 유효하지 않음"), "최초 에러 발생 지점")
			default:
				return nil, errors2.Wrap(err, "최초 에러 발생 지점")
			}
		}
		return nil, err
	}

	// 토큰 클레임 확인
	if claims, ok := token.Claims.(*Claims); ok && token.Valid {
		if !slices.Contains(issuers, claims.Issuer) {
			return nil, errors2.Wrap(fmt.Errorf("예상치 못한 발급자: %s", claims.Issuer), "최초 에러 발생 지점")
		}
		if !slices.Contains(audiences, claims.Audience) {
			return nil, errors2.Wrap(fmt.Errorf("예상치 못한 대상자: %s", claims.Audience), "최초 에러 발생 지점")
		}
		return claims, nil
	}

	return nil, errors2.Wrap(fmt.Errorf("클레임이 유효하지 않음"), "최초 에러 발생 지점")
}

func joinForAnonymous(c *gin.Context, payload *Claims, year int, gender string, provider string, db *sql.DB) (*models.Member, error) {
	m := &models.Member{Provider: provider, Email: payload.Email, Nickname: null.StringFrom("Anonymous"), Birthyear: null.IntFrom(year), Gender: null.StringFrom(gender)}
	err := m.Insert(c.Request.Context(), db, boil.Infer())
	if err != nil {
		return nil, errors2.Wrap(fmt.Errorf("error inserting member %s", err.Error()), "최초 에러 발생 지점")
	}
	return m, nil
}

// 랜덤 닉네임 제조기
var (
	firstPart  = []string{"귀여운", "멋쟁이", "행복한", "슬픈", "도도한", "스윗한", "차가운"}
	secondPart = []string{"고양이", "강아지", "토끼", "여우", "곰", "사자", "호랑이", "부엉이", "펭귄", "코끼리"}
)

// 외국어 앱으로 가입한 회원의 이름은 언어와 상관없이 영어다
var (
	firstPartEn  = []string{"Cute", "Cool", "Happy", "Dreamy", "Proud", "Sweet", "Chill"}
	secondPartEn = []string{"Cat", "Puppy", "Rabbit", "Fox", "Bear", "Lion", "Tiger", "Owl", "Penguin", "Elephant"}
)

func generateRandomNickname(lang string) string {
	first, second := firstPart, secondPart
	if lang != "" {
		first, second = firstPartEn, secondPartEn
	}
	return first[rand.Intn(len(first))] + " " + second[rand.Intn(len(second))]
}

const firstListNameEn = "My playlist"

// firstListName is the name of the list a new member starts with.
func firstListName(nickname string) string {
	first, second, _ := strings.Cut(nickname, " ")
	if slices.Contains(firstPartEn, first) && slices.Contains(secondPartEn, second) {
		return firstListNameEn
	}
	return nickname + "의 플레이리스트"
}
