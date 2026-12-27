package handler

import (
	"SingSong-Server/internal/pkg"
	"context"
	"database/sql"
	"fmt"
	"log"
	"net/http"

	firebase "firebase.google.com/go/v4"
	"github.com/gin-gonic/gin"
)

const (
	konoSongDays      = 7
	konoSongMaxKonos  = 30
	konoSongMaxSongs  = 10
	konoSongMaxRows   = 300
	konoPickDays      = 30 // 이 안에는 같은 사람이 같은 노래로 두 번 알리지 않는다
	locationLogMonths = 6  // 확인자료를 6개월 이상 남기라는 방통위 권고
)

// konoSongLive: 지우기 전이라도 7일이 지나면 안 보이고 알림도 가지 않는다.
var konoSongLive = fmt.Sprintf(`created_at > now() - interval '%d days'`, konoSongDays)

type KonoSong struct {
	SongID     int64  `json:"songId"`
	SongNumber int    `json:"songNumber"`
	SongName   string `json:"songName"`
	ArtistName string `json:"artistName"`
	Mine       bool   `json:"mine"`
}

type KonoSongSpot struct {
	KonoPin
	Songs []KonoSong `json:"songs"`
}

type KonoPoint struct {
	Lat float64 `json:"lat"`
	Lng float64 `json:"lng"`
}

type KonoSongsResponse struct {
	Konos   []KonoSongSpot `json:"konos"`
	Nearest *KonoPoint     `json:"nearest"` // 범위 안에 없을 때만, 노래가 있는 가장 가까운 코노
}

// KonoSongs godoc
// @Summary      범위 안 코노에 떠 있는 노래
// @Description  최근 7일 안에 띄운 노래. 코노 30곳, 코노마다 10곡까지. 누가 언제 띄웠는지는 주지 않고 내 것만 mine:true. 범위 안에 없으면 nearest에 가장 가까운 코노의 자리(전국에 없으면 null)
// @Tags         Kono
// @Produce      json
// @Param        minLat query number true "남쪽"
// @Param        minLng query number true "서쪽"
// @Param        maxLat query number true "북쪽"
// @Param        maxLng query number true "동쪽"
// @Success      200 {object} pkg.BaseResponseStruct{data=KonoSongsResponse} "성공"
// @Router       /v1/konos/songs [get]
// @Security BearerAuth
func KonoSongs(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		b, ok := konoBox(c)
		if !ok {
			return
		}
		out, err := listKonoSongs(c.Request.Context(), db, c.GetInt64("memberId"), b)
		if err != nil {
			keepListFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", out)
	}
}

func listKonoSongs(ctx context.Context, db *sql.DB, memberID int64, b [4]float64) (KonoSongsResponse, error) {
	out := KonoSongsResponse{Konos: []KonoSongSpot{}}
	rows, err := db.QueryContext(ctx, fmt.Sprintf(`
		select k.kono_id, k.name, k.lat, k.lng, %s as coin,
			exists (select 1 from %s r where r.kono_id = k.kono_id) as rated,
			s.song_info_id, coalesce(s.song_number, 0), s.song_name, s.artist_name, t.mine
		from (select x.kono_id, x.song_info_id, max(x.created_at) as at, bool_or(x.member_id = $5) as mine
			from kono_song x
			join kono xk on xk.kono_id = x.kono_id and xk.open and xk.lat between $1 and $2 and xk.lng between $3 and $4
			join song_info xs on xs.song_info_id = x.song_info_id and xs.deleted_at is null
			where x.%s group by x.kono_id, x.song_info_id
			order by mine desc, at desc limit %d) t
		join kono k on k.kono_id = t.kono_id
		join song_info s on s.song_info_id = t.song_info_id
		%s
		order by t.mine desc, t.at desc`, konoCoinExpr, konoRealRatings, konoSongLive, konoSongMaxRows, konoVotes),
		b[0], b[1], b[2], b[3], memberID)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	index := map[int64]int{}
	for rows.Next() {
		var p KonoPin
		var s KonoSong
		if err := rows.Scan(&p.KonoID, &p.Name, &p.Lat, &p.Lng, &p.Coin, &p.Rated,
			&s.SongID, &s.SongNumber, &s.SongName, &s.ArtistName, &s.Mine); err != nil {
			return out, err
		}
		i, seen := index[p.KonoID]
		if !seen {
			if len(out.Konos) == konoSongMaxKonos {
				continue
			}
			i = len(out.Konos)
			index[p.KonoID] = i
			out.Konos = append(out.Konos, KonoSongSpot{KonoPin: p})
		}
		if len(out.Konos[i].Songs) < konoSongMaxSongs {
			out.Konos[i].Songs = append(out.Konos[i].Songs, s)
		}
	}
	if err := rows.Err(); err != nil || len(out.Konos) > 0 {
		return out, err
	}

	// 위도에 따라 경도 1도의 길이가 달라 cos로 맞춘다. 우리나라 안에서 순서를 고르는 데는 이만하면 된다.
	var near KonoPoint
	err = db.QueryRowContext(ctx, `
		select k.lat, k.lng from kono_song t
		join kono k on k.kono_id = t.kono_id and k.open
		join song_info s on s.song_info_id = t.song_info_id and s.deleted_at is null
		where t.`+konoSongLive+`
		order by (k.lat - $1::float8) ^ 2 + ((k.lng - $2::float8) * cos(radians($1::float8))) ^ 2 limit 1`,
		(b[0]+b[1])/2, (b[2]+b[3])/2).Scan(&near.Lat, &near.Lng)
	if err == sql.ErrNoRows {
		return out, nil
	}
	if err == nil {
		out.Nearest = &near
	}
	return out, err
}

type KonoSongRequest struct {
	KonoID int64 `json:"konoId" binding:"required"`
	SongID int64 `json:"songId" binding:"required"`
}

type PutKonoSongRequest struct {
	KonoSongRequest
	On *bool `json:"on" binding:"required"`
}

// PutKonoSong godoc
// @Summary      부른 노래를 코노 지도에 띄우거나 내린다 (회원 전용)
// @Description  on=true면 7일 동안 띄운다(다시 보내면 7일을 새로 센다). 위치정보 이용에 동의하지 않았거나 게스트면 403, 없거나 닫힌 코노·없는 곡이면 404. 50m 안인지는 앱이 본다. 코노 번호는 접속 로그에 남지 않게 본문으로 받는다
// @Tags         Kono
// @Accept       json
// @Produce      json
// @Param        body body PutKonoSongRequest true "코노, 곡, 띄울지"
// @Success      200 {object} pkg.BaseResponseStruct "성공"
// @Router       /v1/konos/songs [put]
// @Security BearerAuth
func PutKonoSong(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req PutKonoSongRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - "+err.Error(), nil)
			return
		}
		if rejectGuestID(c, db) {
			return
		}
		memberID, ctx := c.GetInt64("memberId"), c.Request.Context()
		if !*req.On {
			if _, err := db.ExecContext(ctx, `delete from kono_song where member_id = $1 and kono_id = $2 and song_info_id = $3`,
				memberID, req.KonoID, req.SongID); err != nil {
				keepListFail(c, err)
				return
			}
			pkg.BaseResponse(c, http.StatusOK, "success", nil)
			return
		}

		// 동의 행을 잠그고 넣는다: 철회와 겹쳐도 철회한 뒤에 남는 곡이 없다. 이용 기록도 함께 쓴다.
		var consented bool
		var floated int
		err := db.QueryRowContext(ctx, `
			with ok as (select member_id from member_location_consent where member_id = $1 for share),
			ins as (
				insert into kono_song (member_id, kono_id, song_info_id)
				select ok.member_id, k.kono_id, s.song_info_id from ok
				join kono k on k.kono_id = $2 and k.open
				join song_info s on s.song_info_id = $3 and s.deleted_at is null
				on conflict (member_id, kono_id, song_info_id) do update set created_at = now()
				returning member_id),
			logged as (insert into location_log (member_id, action) select member_id, 'KONO_SONG' from ins returning 1)
			select exists (select 1 from ok), (select count(*) from logged)`,
			memberID, req.KonoID, req.SongID).Scan(&consented, &floated)
		switch {
		case err != nil:
			keepListFail(c, err)
		case !consented:
			pkg.BaseResponse(c, http.StatusForbidden, "error - location consent required", nil)
		case floated == 0:
			pkg.BaseResponse(c, http.StatusNotFound, "error - no kono or song", nil)
		default:
			pkg.BaseResponse(c, http.StatusOK, "success", nil)
		}
	}
}

// PickKonoSong godoc
// @Summary      지도에 떠 있는 노래를 담았다고 알린다
// @Description  담기는 앱이 보관함 API로 따로 한다. 그 노래를 띄운 다른 회원에게 알림을 보낸다. 같은 사람이 같은 노래로 30일 안에 두 번 알리지 않는다
// @Tags         Kono
// @Accept       json
// @Produce      json
// @Param        body body KonoSongRequest true "코노와 곡"
// @Success      200 {object} pkg.BaseResponseStruct "성공"
// @Router       /v1/konos/songs/pick [post]
// @Security BearerAuth
func PickKonoSong(db *sql.DB, firebaseApp *firebase.App) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req KonoSongRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - "+err.Error(), nil)
			return
		}
		rows, err := db.QueryContext(c.Request.Context(), `
			insert into kono_song_pick (owner_id, song_info_id, picker_id)
			select member_id, song_info_id, $1 from kono_song
			where kono_id = $2 and song_info_id = $3 and member_id <> $1 and `+konoSongLive+`
			on conflict do nothing returning owner_id`, c.GetInt64("memberId"), req.KonoID, req.SongID)
		if err != nil {
			keepListFail(c, err)
			return
		}
		defer rows.Close()
		var owners []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				keepListFail(c, err)
				return
			}
			owners = append(owners, id)
		}
		if err := rows.Err(); err != nil {
			keepListFail(c, err)
			return
		}
		if len(owners) > 0 {
			go notifyKonoSongPicked(db, firebaseApp, owners, req.SongID)
		}
		pkg.BaseResponse(c, http.StatusOK, "success", nil)
	}
}

// 어느 코노인지는 알림에 적지 않는다: 잠금 화면에 뜨고 알림 목록에 7일 넘게 남는다.
func notifyKonoSongPicked(db *sql.DB, firebaseApp *firebase.App, owners []int64, songID int64) {
	var name, artist string
	if err := db.QueryRow(`select song_name, artist_name from song_info where song_info_id = $1`, songID).Scan(&name, &artist); err != nil {
		log.Printf("kono song pick: reading song %d: %v", songID, err)
		return
	}
	message := NotificationMessage{
		Title:             "누가 내 노래를 담아 갔어요",
		Body:              name + " - " + artist,
		ReceiverMemberIds: owners,
		ScreenType:        SongScreen,
		ScreenTypeId:      songID,
	}
	SendNotification(db, firebaseApp, message)
	SaveNotificationHistory(db, message)
}

type LocationConsentRequest struct {
	Agreed *bool `json:"agreed" binding:"required"`
}

type LocationConsentResponse struct {
	Agreed bool `json:"agreed"`
}

// GetLocationConsent godoc
// @Summary      위치정보 이용에 동의했는지
// @Tags         Member
// @Produce      json
// @Success      200 {object} pkg.BaseResponseStruct{data=LocationConsentResponse} "성공"
// @Router       /v1/member/location-consent [get]
// @Security BearerAuth
func GetLocationConsent(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var out LocationConsentResponse
		if err := db.QueryRowContext(c.Request.Context(), `select exists (select 1 from member_location_consent where member_id = $1)`,
			c.GetInt64("memberId")).Scan(&out.Agreed); err != nil {
			keepListFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", out)
	}
}

// PutLocationConsent godoc
// @Summary      위치정보 이용 동의를 저장하거나 철회한다 (회원 전용)
// @Description  철회하면 코노 지도에 띄운 노래도 모두 지운다. 게스트는 403
// @Tags         Member
// @Accept       json
// @Produce      json
// @Param        body body LocationConsentRequest true "동의 여부"
// @Success      200 {object} pkg.BaseResponseStruct{data=LocationConsentResponse} "성공"
// @Router       /v1/member/location-consent [put]
// @Security BearerAuth
func PutLocationConsent(db *sql.DB) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req LocationConsentRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			pkg.BaseResponse(c, http.StatusBadRequest, "error - "+err.Error(), nil)
			return
		}
		if rejectGuestID(c, db) {
			return
		}
		memberID, ctx := c.GetInt64("memberId"), c.Request.Context()
		if *req.Agreed {
			// 회원 행을 잠근다: 탈퇴와 겹쳐도, 탈퇴한 뒤 남은 토큰으로도 동의가 되살아나지 않는다
			var member bool
			if err := db.QueryRowContext(ctx, `
				with m as (select member_id from member where member_id = $1 and deleted_at is null for share),
				ins as (insert into member_location_consent (member_id) select member_id from m on conflict do nothing)
				select exists (select 1 from m)`, memberID).Scan(&member); err != nil {
				keepListFail(c, err)
				return
			}
			if !member {
				pkg.BaseResponse(c, http.StatusForbidden, "error - no such member", nil)
				return
			}
		} else if err := eraseKonoSongs(ctx, db, memberID); err != nil {
			keepListFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", LocationConsentResponse{Agreed: *req.Agreed})
	}
}

// eraseKonoSongs: 동의를 먼저 지운다. 띄우는 중인 요청이 끝나기를 기다렸다가 그 곡까지 지운다.
func eraseKonoSongs(ctx context.Context, db *sql.DB, memberID int64) error {
	for _, q := range []string{`delete from member_location_consent where member_id = $1`, `delete from kono_song where member_id = $1`} {
		if _, err := db.ExecContext(ctx, q, memberID); err != nil {
			return err
		}
	}
	return nil
}

// PurgeKonoSongs: 7일 지난 노래, 30일 지난 담기 기록, 6개월 지난 위치정보 이용 기록을 지운다.
func PurgeKonoSongs(ctx context.Context, db *sql.DB) error {
	for _, q := range []string{
		`delete from kono_song where not (` + konoSongLive + `)`,
		fmt.Sprintf(`delete from kono_song_pick where created_at < now() - interval '%d days'`, konoPickDays),
		fmt.Sprintf(`delete from location_log where created_at < now() - interval '%d months'`, locationLogMonths),
	} {
		if _, err := db.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}
