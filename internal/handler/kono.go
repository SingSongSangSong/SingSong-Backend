package handler

import (
	"SingSong-Server/internal/pkg"
	"database/sql"
	"fmt"
	"log"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
)

// The one place the 코노지도 thresholds live (A2/A3 reuse them).
const (
	konoRatingDays   = 180
	konoMaxList      = 500
	konoCoinMinVotes = 2
)

// konoRealRatings: ratings that count — recent, member not deleted, no SAMPLE accounts.
var konoRealRatings = fmt.Sprintf(`(select r.* from kono_rating r
	join member m on m.member_id = r.member_id and m.deleted_at is null and m.provider <> 'SAMPLE'
	where r.updated_at > now() - interval '%d days')`, konoRatingDays)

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
		var b [4]float64
		for i, k := range []string{"minLat", "maxLat", "minLng", "maxLng"} {
			v, err := strconv.ParseFloat(c.Query(k), 64)
			if err != nil || v != v { // NaN
				pkg.BaseResponse(c, http.StatusBadRequest, "bad box: "+k, nil)
				return
			}
			b[i] = v
		}
		if b[0] > b[1] || b[2] > b[3] {
			pkg.BaseResponse(c, http.StatusBadRequest, "bad box: min > max", nil)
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
	KonoID   int64       `json:"konoId"`
	Name     string      `json:"name"`
	Address  *string     `json:"address"`
	Coin     *bool       `json:"coin"`
	Raters   int         `json:"raters"`
	Ratings  KonoRatings `json:"ratings"`
	Machine  *string     `json:"machine"`
	Phone    *string     `json:"phone"`
	PlaceURL *string     `json:"placeUrl"`
}

// KonoDetail godoc
// @Summary      코노 상세
// @Description  최근 180일 평가 요약. 전화·링크는 카카오에서 실시간 조회(저장 안 함, 실패하면 null).
// @Tags         Kono
// @Produce      json
// @Param        konoId path int true "코노 ID"
// @Success      200 {object} pkg.BaseResponseStruct{data=KonoDetailResponse} "성공"
// @Router       /v1/konos/{konoId} [get]
func KonoDetail(db *sql.DB, lookup PlaceLookup) gin.HandlerFunc {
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
				 from (select machine, count(*) n from %[2]s r where r.kono_id = k.kono_id and machine is not null group by machine) t)
			from kono k %s where k.open and k.kono_id = $1`, konoCoinExpr, konoRealRatings, konoVotes), id).
			Scan(&d.KonoID, &d.Name, &d.Address, &lat, &lng, &d.Coin, &d.Raters,
				&r.Mic.Avg, &r.Mic.Count, &r.Echo.Avg, &r.Echo.Count, &r.Sound.Avg, &r.Sound.Count,
				&r.Clean.Avg, &r.Clean.Count, &r.NewSongs.Avg, &r.NewSongs.Count, &r.Wait.Avg, &r.Wait.Count, &d.Machine)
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
		phone, link, err := lookup(c.Request.Context(), d.Name, lat, lng)
		if err != nil {
			log.Printf("kono %d kakao lookup: %v", id, err)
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
