package handler

import (
	"SingSong-Server/internal/pkg"
	"database/sql"
	"fmt"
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
