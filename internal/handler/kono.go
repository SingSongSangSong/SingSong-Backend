package handler

import (
	"SingSong-Server/internal/db/models"
	"SingSong-Server/internal/pkg"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/volatiletech/sqlboiler/v4/queries/qm"
)

// The one place the 코노지도 thresholds live (A2/A3 reuse them).
const (
	konoRatingDays   = 180
	konoMaxList      = 500
	konoCoinMinVotes = 2
)

// konoRealRatings: ratings that count — recent, from a current member or left behind anonymously by one who withdrew, no SAMPLE accounts.
var konoRealRatings = fmt.Sprintf(`(select r.* from kono_rating r
	left join member m on m.member_id = r.member_id
	where (r.member_id is null or (m.deleted_at is null and m.provider <> 'SAMPLE'))
	and r.updated_at > now() - interval '%d days')`, konoRatingDays)

// konoVotes is a lateral join giving yes/no coin votes per kono k.
var konoVotes = `left join lateral (select count(*) filter (where r.is_coin) as yes, count(*) filter (where not r.is_coin) as no
	from ` + konoRealRatings + ` r where r.kono_id = k.kono_id) v on true`

// konoCoinExpr: needs konoVotes as v and kono as k. true/false by majority of >= konoCoinMinVotes votes, else name_coin, else null.
var konoCoinExpr = fmt.Sprintf(`(case when v.yes + v.no >= %d and v.yes <> v.no then v.yes > v.no when k.name_coin then true end)`, konoCoinMinVotes)

type KonoPin struct {
	KonoID int64   `json:"konoId"`
	Name   string  `json:"name"`
	Lat    float64 `json:"lat"`
	Lng    float64 `json:"lng"`
	Coin   *bool   `json:"coin"`
	Rated  bool    `json:"rated"`
}

type KonoListResponse struct {
	Konos     []KonoPin `json:"konos"`
	Truncated bool      `json:"truncated"`
}

// konoBox reads the map box as minLat, maxLat, minLng, maxLng. false: the 400 is already written.
func konoBox(c *gin.Context) (b [4]float64, ok bool) {
	for i, k := range []string{"minLat", "maxLat", "minLng", "maxLng"} {
		v, err := strconv.ParseFloat(c.Query(k), 64)
		if err != nil || v != v { // NaN
			pkg.BaseResponse(c, http.StatusBadRequest, "bad box: "+k, nil)
			return b, false
		}
		b[i] = v
	}
	if b[0] > b[1] || b[2] > b[3] {
		pkg.BaseResponse(c, http.StatusBadRequest, "bad box: min > max", nil)
		return b, false
	}
	return b, true
}

// KonoList godoc
// @Summary      범위 안 코노 목록
// @Description  범위 안 영업 중 코노 최대 500개. 넘으면 truncated:true. coin=true면 코인으로 판단된 곳만.
// @Tags         Kono
// @Produce      json
// @Param        minLat query number true "남쪽"
// @Param        minLng query number true "서쪽"
// @Param        maxLat query number true "북쪽"
// @Param        maxLng query number true "동쪽"
// @Param        coin query bool false "코인만"
// @Success      200 {object} pkg.BaseResponseStruct{data=KonoListResponse} "성공"
// @Router       /v1/konos [get]
func KonoList(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		b, ok := konoBox(c)
		if !ok {
			return
		}
		coinOnly := ""
		if c.Query("coin") == "true" {
			coinOnly = "where t.coin"
		}
		rows, err := db.QueryContext(c.Request.Context(), fmt.Sprintf(`select * from (
			select k.kono_id, k.name, k.lat, k.lng, %s as coin,
				exists (select 1 from %s r where r.kono_id = k.kono_id) as rated
			from kono k %s
			where k.open and k.lat between $1 and $2 and k.lng between $3 and $4) t
			%s order by t.kono_id limit %d`, konoCoinExpr, konoRealRatings, konoVotes, coinOnly, konoMaxList+1),
			b[0], b[1], b[2], b[3])
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}
		defer rows.Close()
		out := KonoListResponse{Konos: []KonoPin{}}
		for rows.Next() {
			var p KonoPin
			if err = rows.Scan(&p.KonoID, &p.Name, &p.Lat, &p.Lng, &p.Coin, &p.Rated); err != nil {
				break
			}
			out.Konos = append(out.Konos, p)
		}
		if err == nil {
			err = rows.Err()
		}
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}
		if len(out.Konos) > konoMaxList {
			out.Konos, out.Truncated = out.Konos[:konoMaxList], true
		}
		pkg.BaseResponse(c, http.StatusOK, "success", out)
	}
}

type KonoAvg struct {
	Avg   *float64 `json:"avg"`
	Count int      `json:"count"`
}

type KonoRatings struct {
	Mic      KonoAvg `json:"mic"`
	Echo     KonoAvg `json:"echo"`
	Sound    KonoAvg `json:"sound"`
	Clean    KonoAvg `json:"clean"`
	NewSongs KonoAvg `json:"newSongs"`
	Wait     KonoAvg `json:"wait"`
}

type KonoDetailResponse struct {
	KonoID  int64       `json:"konoId"`
	Name    string      `json:"name"`
	Address *string     `json:"address"`
	Coin    *bool       `json:"coin"`
	Raters  int         `json:"raters"`
	Ratings KonoRatings `json:"ratings"`
	Machine *string     `json:"machine"`
	// 천 원에 몇 곡(4는 4곡 이상, 0은 시간제). 가장 많이 나온 답, 같으면 최근 답
	SongsPer1000 *int16  `json:"songsPer1000"`
	Phone        *string `json:"phone"`
	PlaceURL     *string `json:"placeUrl"`
}

// KonoDetail godoc
// @Summary      코노 상세
// @Description  최근 180일 평가 요약. 전화·링크는 카카오에서 실시간 조회(저장 안 함, 실패하면 null).
// @Tags         Kono
// @Produce      json
// @Param        konoId path int true "코노 ID"
// @Success      200 {object} pkg.BaseResponseStruct{data=KonoDetailResponse} "성공"
// @Router       /v1/konos/{konoId} [get]
func KonoDetail(db *sql.DB, rdb *redis.Client, lookup PlaceLookup) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := strconv.ParseInt(c.Param("konoId"), 10, 64)
		if err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "bad konoId", nil)
			return
		}
		var d KonoDetailResponse
		var lat, lng float64
		r := &d.Ratings
		err = db.QueryRowContext(c.Request.Context(), fmt.Sprintf(`select k.kono_id, k.name, k.address, k.lat, k.lng, %s,
				(select count(*) from %[2]s r where r.kono_id = k.kono_id),
				(select round(avg(mic)::numeric, 2)::float8 from %[2]s r where r.kono_id = k.kono_id), (select count(mic) from %[2]s r where r.kono_id = k.kono_id),
				(select round(avg(echo)::numeric, 2)::float8 from %[2]s r where r.kono_id = k.kono_id), (select count(echo) from %[2]s r where r.kono_id = k.kono_id),
				(select round(avg(sound)::numeric, 2)::float8 from %[2]s r where r.kono_id = k.kono_id), (select count(sound) from %[2]s r where r.kono_id = k.kono_id),
				(select round(avg(clean)::numeric, 2)::float8 from %[2]s r where r.kono_id = k.kono_id), (select count(clean) from %[2]s r where r.kono_id = k.kono_id),
				(select round(avg(new_songs)::numeric, 2)::float8 from %[2]s r where r.kono_id = k.kono_id), (select count(new_songs) from %[2]s r where r.kono_id = k.kono_id),
				(select round(avg(wait)::numeric, 2)::float8 from %[2]s r where r.kono_id = k.kono_id), (select count(wait) from %[2]s r where r.kono_id = k.kono_id),
				(select case when count(*) = 1 or (array_agg(n order by n desc))[1] > (array_agg(n order by n desc))[2] then (array_agg(machine order by n desc))[1] end
				 from (select machine, count(*) n from %[2]s r where r.kono_id = k.kono_id and machine is not null group by machine) t),
				(select songs_per_1000 from %[2]s r where r.kono_id = k.kono_id and songs_per_1000 is not null
				 group by songs_per_1000 order by count(*) desc, max(updated_at) desc limit 1)
			from kono k %s where k.open and k.kono_id = $1`, konoCoinExpr, konoRealRatings, konoVotes), id).
			Scan(&d.KonoID, &d.Name, &d.Address, &lat, &lng, &d.Coin, &d.Raters,
				&r.Mic.Avg, &r.Mic.Count, &r.Echo.Avg, &r.Echo.Count, &r.Sound.Avg, &r.Sound.Count,
				&r.Clean.Avg, &r.Clean.Count, &r.NewSongs.Avg, &r.NewSongs.Count, &r.Wait.Avg, &r.Wait.Count, &d.Machine, &d.SongsPer1000)
		if err == sql.ErrNoRows {
			pkg.BaseResponse(c, http.StatusNotFound, "kono not found", nil)
			return
		}
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}
		// Kakao outage must not reach Sentry (it would bury real alerts); just log and omit phone/link.
		var phone, link string
		if kakaoAllowed(c.Request.Context(), rdb, clientIP(c), time.Now()) {
			if phone, link, err = lookup(c.Request.Context(), d.Name, lat, lng); err != nil {
				log.Printf("kono %d kakao lookup: %v", id, err)
			}
		}
		if phone != "" {
			d.Phone = &phone
		}
		if link != "" {
			d.PlaceURL = &link
		}
		pkg.BaseResponse(c, http.StatusOK, "success", d)
	}
}

type KonoRateRequest struct {
	Mic      *int16  `json:"mic"`
	Echo     *int16  `json:"echo"`
	Sound    *int16  `json:"sound"`
	Clean    *int16  `json:"clean"`
	NewSongs *int16  `json:"newSongs"`
	Wait     *int16  `json:"wait"`
	Machine  *string `json:"machine"`
	IsCoin   *bool   `json:"isCoin"`

	SongsPer1000 *int16 `json:"songsPer1000"`
}

// KonoRate godoc
// @Summary      코노 평가 저장 (회원 전용)
// @Description  보낸 항목만 덮어쓴다(안 보낸 항목은 유지). 항목은 1~3, machine은 TJ|KY|BOTH, songsPer1000은 천 원에 몇 곡(0 시간제, 1~3, 4는 4곡 이상). 게스트는 403.
// @Tags         Kono
// @Accept       json
// @Produce      json
// @Param        konoId path int true "코노 ID"
// @Param        body body KonoRateRequest true "평가"
// @Success      200 {object} pkg.BaseResponseStruct "성공"
// @Router       /v1/konos/{konoId}/rating [put]
func KonoRate(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := strconv.ParseInt(c.Param("konoId"), 10, 64)
		if err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "bad konoId", nil)
			return
		}
		var req KonoRateRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - "+err.Error(), nil)
			return
		}
		scores := []*int16{req.Mic, req.Echo, req.Sound, req.Clean, req.NewSongs, req.Wait}
		anySet := req.Machine != nil || req.IsCoin != nil || req.SongsPer1000 != nil
		for _, v := range scores {
			if v != nil {
				anySet = true
				if *v < 1 || *v > 3 {
					pkg.BaseResponse(c, http.StatusBadRequest, "rating must be 1..3", nil)
					return
				}
			}
		}
		if req.Machine != nil && *req.Machine != "TJ" && *req.Machine != "KY" && *req.Machine != "BOTH" {
			pkg.BaseResponse(c, http.StatusBadRequest, "machine must be TJ, KY or BOTH", nil)
			return
		}
		if n := req.SongsPer1000; n != nil && (*n < 0 || *n > 4) {
			pkg.BaseResponse(c, http.StatusBadRequest, "songsPer1000 must be 0..4", nil)
			return
		}
		if !anySet {
			pkg.BaseResponse(c, http.StatusBadRequest, "no rating given", nil)
			return
		}

		memberId, exists := c.Get("memberId")
		if !exists {
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - memberId not found", nil)
			return
		}
		member, err := models.Members(qm.Where("member_id = ? and deleted_at is null", memberId.(int64))).One(c.Request.Context(), db)
		if errors.Is(err, sql.ErrNoRows) {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - invalid member", nil)
			return
		}
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}
		if rejectGuest(c, member) {
			return
		}

		// Insert-select from open konos only: 0 rows means missing or closed.
		res, err := db.ExecContext(c.Request.Context(), `insert into kono_rating
				(member_id, kono_id, mic, echo, sound, clean, new_songs, wait, machine, is_coin, songs_per_1000, updated_at)
			select $1, k.kono_id, $3, $4, $5, $6, $7, $8, $9, $10, $11, now() from kono k where k.kono_id = $2 and k.open
			on conflict (member_id, kono_id) do update set
				mic = coalesce(excluded.mic, kono_rating.mic), echo = coalesce(excluded.echo, kono_rating.echo),
				sound = coalesce(excluded.sound, kono_rating.sound), clean = coalesce(excluded.clean, kono_rating.clean),
				new_songs = coalesce(excluded.new_songs, kono_rating.new_songs), wait = coalesce(excluded.wait, kono_rating.wait),
				machine = coalesce(excluded.machine, kono_rating.machine), is_coin = coalesce(excluded.is_coin, kono_rating.is_coin),
				songs_per_1000 = coalesce(excluded.songs_per_1000, kono_rating.songs_per_1000),
				updated_at = now()`,
			memberId.(int64), id, req.Mic, req.Echo, req.Sound, req.Clean, req.NewSongs, req.Wait, req.Machine, req.IsCoin, req.SongsPer1000)
		if err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}
		if n, _ := res.RowsAffected(); n == 0 {
			pkg.BaseResponse(c, http.StatusNotFound, "kono not found", nil)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", nil)
	}
}

type KonoMyRatingResponse struct {
	Rated bool `json:"rated"`
}

// KonoMyRating godoc
// @Summary      내가 이 코노를 평가했는지
// @Description  한 번이라도 평가했으면 true(180일 지난 평가도 셈). 홈 평가 카드가 다시 묻지 않게 쓴다.
// @Tags         Kono
// @Produce      json
// @Param        konoId path int true "코노 ID"
// @Success      200 {object} pkg.BaseResponseStruct{data=KonoMyRatingResponse} "성공"
// @Security     BearerAuth
// @Router       /v1/konos/{konoId}/rating [get]
func KonoMyRating(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := strconv.ParseInt(c.Param("konoId"), 10, 64)
		if err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "bad konoId", nil)
			return
		}
		memberId, exists := c.Get("memberId")
		if !exists {
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - memberId not found", nil)
			return
		}
		var out KonoMyRatingResponse
		if err = db.QueryRowContext(c.Request.Context(),
			`select exists (select 1 from kono_rating where member_id = $1 and kono_id = $2)`,
			memberId.(int64), id).Scan(&out.Rated); err != nil {
			pkg.SendToSentryWithStack(c, err)
			pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", out)
	}
}
