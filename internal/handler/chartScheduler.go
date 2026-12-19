package handler

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"time"

	"github.com/pkg/errors"
	"github.com/redis/go-redis/v9"
	"github.com/volatiletech/null/v8"
)

// JSON 형태는 chart.go(OldChartResponse)·chartV2.go(V2RedisChartResponse)가 읽는 형식이다. is_mr/is_live/new는 0/1 정수.
type SongStruct struct {
	SongInfoID      int         `json:"song_info_id"`
	TotalScore      float64     `json:"total_score"`
	SongName        string      `json:"song_name"`
	ArtistName      string      `json:"artist_name"`
	SongNumber      int         `json:"song_number"`
	IsMR            int         `json:"is_mr"`
	IsLive          int         `json:"is_live"`
	Album           null.String `json:"album,omitempty"`
	Gender          null.String `json:"gender"`
	AgeGroup        string      `json:"age_group"`
	MelonSongID     null.String `json:"melon_song_id,omitempty"`
	LyricsVideoLink null.String `json:"lyrics_video_link,omitempty"`
	TJYoutubeLink   null.String `json:"tj_youtube_link,omitempty"`
	Ranking         int         `json:"ranking"`
	RankingChange   int         `json:"ranking_change"`
	New             int         `json:"new"`
	Members         int         `json:"-"` // 행동한 서로 다른 회원 수(사용자 기반 기준)
}

const (
	chartSize = 20
	// 이보다 적은 회원이 행동한 곡은 사용자 기반으로 올리지 않는다(한 사람이 띄우는 것 방지).
	minChartMembers = 10
)

var (
	chartGenders   = []string{"MALE", "FEMALE", "MIXED"}
	chartAgeGroups = []string{"ALL", "10", "20", "30", "40+"}
)

// 읽기 핸들러가 time.Local=Asia/Seoul 에서 키를 만들므로, 쓰는 쪽도 항상 KST로 포맷한다.
func chartKeyBase(t time.Time) (string, error) {
	kst, err := time.LoadLocation("Asia/Seoul")
	if err != nil {
		return "", errors.Wrap(err, "Asia/Seoul 로드 실패")
	}
	return t.In(kst).Format("2006-01-02-15") + "-Hot_Trend", nil
}

// BuildChart는 now가 속한 시간대와 다음 시간대의 차트를 Redis에 쓴다.
func BuildChart(ctx context.Context, db *sql.DB, rdb *redis.Client, now time.Time) error {
	curBase, err := chartKeyBase(now)
	if err != nil {
		return err
	}
	nextBase, _ := chartKeyBase(now.Add(time.Hour))
	prevBase, _ := chartKeyBase(now.Add(-time.Hour))

	history, err := queryHistory(ctx, db)
	if err != nil {
		return err
	}
	popular, err := queryPopular(ctx, db)
	if err != nil {
		return err
	}
	// 편집 차트를 못 읽어도 차트는 만든다. 이 작업은 CronJob이라 Sentry 대신 로그가 보이는 곳이다.
	picks, err := queryPicks(ctx, db)
	if err != nil {
		log.Printf("chart_pick skipped: %v", err)
		picks = map[string]map[string][]SongStruct{}
	}

	scored := map[string]map[string][]SongStruct{}
	for _, g := range chartGenders {
		scored[g] = map[string][]SongStruct{}
		for _, a := range chartAgeGroups {
			scored[g][a] = []SongStruct{}
		}
	}
	for _, row := range history {
		scored["MIXED"]["ALL"] = updateData(scored["MIXED"]["ALL"], row, "MIXED", "ALL")
		if row.AgeGroup != "ALL" {
			scored["MIXED"][row.AgeGroup] = updateData(scored["MIXED"][row.AgeGroup], row, "MIXED", row.AgeGroup)
		}
		if g := row.Gender.String; g == "MALE" || g == "FEMALE" {
			scored[g]["ALL"] = updateData(scored[g]["ALL"], row, g, "ALL")
			if row.AgeGroup != "ALL" {
				scored[g][row.AgeGroup] = updateData(scored[g][row.AgeGroup], row, g, row.AgeGroup)
			}
		}
	}

	prev, err := fetchChart(ctx, rdb, prevBase)
	if err != nil {
		return err
	}
	cur := map[string]map[string][]SongStruct{}
	next := map[string]map[string][]SongStruct{}
	for _, g := range chartGenders {
		cur[g], next[g] = map[string][]SongStruct{}, map[string][]SongStruct{}
		for _, a := range chartAgeGroups {
			// 편집 차트 → 회원 기반 → TJ 인기 순으로 채운다(2026-12-19 사용자 결정).
			members := getTop20ByScore(withMembers(scored[g][a], minChartMembers))
			top := fillFromPopular([]SongStruct{}, picks[g][a], g, a)
			top = fillFromPopular(fillFromPopular(top, members, g, a), popular, g, a)
			cur[g][a] = addRankingInfo(top, prev[g][a])
			next[g][a] = addRankingInfo(top, cur[g][a])
		}
	}

	if err := saveToRedis(ctx, rdb, curBase, cur); err != nil {
		return err
	}
	if err := saveToRedis(ctx, rdb, nextBase, next); err != nil {
		return err
	}
	log.Printf("hot trend charts written: %s, %s", curBase, nextBase)
	return nil
}

func queryHistory(ctx context.Context, db *sql.DB) ([]SongStruct, error) {
	const query = `
		WITH scored_songs AS (
			SELECT
				ma.song_info_id,
				SUM(ma.action_score) AS total_score,
				COUNT(DISTINCT ma.member_id) AS members,
				ma.gender,
				CASE
					WHEN ma.birthyear IS NULL OR ma.birthyear = 0 OR ma.birthyear > extract(year from now())::int THEN 'ALL'
					WHEN extract(year from now())::int - ma.birthyear + 1 BETWEEN 10 AND 19 THEN '10'
					WHEN extract(year from now())::int - ma.birthyear + 1 BETWEEN 20 AND 29 THEN '20'
					WHEN extract(year from now())::int - ma.birthyear + 1 BETWEEN 30 AND 39 THEN '30'
					WHEN extract(year from now())::int - ma.birthyear + 1 > 39 THEN '40+'
					ELSE 'ALL'
				END AS age_group
			FROM member_action AS ma
			WHERE ma.created_at > now() - interval '8 weeks' AND ma.action_type <> 'UNKNOWN'
			GROUP BY ma.song_info_id, ma.gender, 5
		)
		SELECT
			ss.song_info_id,
			ss.total_score,
			ss.members,
			s.song_name,
			s.artist_name,
			s.song_number,
			COALESCE(s.is_mr, false)::int,
			COALESCE(s.is_live, false)::int,
			s.album,
			ss.gender,
			ss.age_group,
			s.melon_song_id,
			s.lyrics_video_link,
			s.tj_youtube_link
		FROM scored_songs ss
		JOIN song_info s ON ss.song_info_id = s.song_info_id`

	rows, err := db.QueryContext(ctx, query)
	if err != nil {
		return nil, errors.Wrap(err, "인기차트 생성을 위한 쿼리 조회 실패")
	}
	defer rows.Close()

	results := make([]SongStruct, 0)
	for rows.Next() {
		var s SongStruct
		if err := rows.Scan(&s.SongInfoID, &s.TotalScore, &s.Members, &s.SongName, &s.ArtistName, &s.SongNumber, &s.IsMR, &s.IsLive,
			&s.Album, &s.Gender, &s.AgeGroup, &s.MelonSongID, &s.LyricsVideoLink, &s.TJYoutubeLink); err != nil {
			return nil, errors.Wrap(err, "인기차트 생성을 위한 쿼리 조회 실패")
		}
		results = append(results, s)
	}
	return results, errors.Wrap(rows.Err(), "인기차트 생성을 위한 쿼리 조회 실패")
}

// 빈 자리를 채울 후보: MR 제외, 점수 순. 이미 들어간 곡이 최대 20개이므로 40개면 어떤 차트든 채우기에 충분하다.
func queryPopular(ctx context.Context, db *sql.DB) ([]SongStruct, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT song_info_id, COALESCE(tj_score,0) + popularity, song_name, artist_name, song_number,
		       0, COALESCE(is_live, false)::int, album, melon_song_id, lyrics_video_link, tj_youtube_link
		FROM song_info
		WHERE NOT COALESCE(is_mr, false)
		ORDER BY COALESCE(tj_score,0) + popularity DESC, song_info_id
		LIMIT $1`, 2*chartSize)
	if err != nil {
		return nil, errors.Wrap(err, "인기도 폴백 쿼리 실패")
	}
	defer rows.Close()

	results := make([]SongStruct, 0)
	for rows.Next() {
		var s SongStruct
		if err := rows.Scan(&s.SongInfoID, &s.TotalScore, &s.SongName, &s.ArtistName, &s.SongNumber, &s.IsMR, &s.IsLive,
			&s.Album, &s.MelonSongID, &s.LyricsVideoLink, &s.TJYoutubeLink); err != nil {
			return nil, errors.Wrap(err, "인기도 폴백 쿼리 실패")
		}
		results = append(results, s)
	}
	return results, errors.Wrap(rows.Err(), "인기도 폴백 쿼리 실패")
}

// 칸별 편집 곡(chart_pick), position 순.
func queryPicks(ctx context.Context, db *sql.DB) (map[string]map[string][]SongStruct, error) {
	rows, err := db.QueryContext(ctx, `
		SELECT cp.gender, cp.age_group, s.song_info_id, s.song_name, s.artist_name, s.song_number,
		       COALESCE(s.is_mr, false)::int, COALESCE(s.is_live, false)::int, s.album, s.melon_song_id, s.lyrics_video_link, s.tj_youtube_link
		FROM chart_pick cp JOIN song_info s ON s.song_info_id = cp.song_info_id
		ORDER BY cp.gender, cp.age_group, cp.position`)
	if err != nil {
		return nil, errors.Wrap(err, "편집 차트 조회 실패")
	}
	defer rows.Close()

	out := map[string]map[string][]SongStruct{}
	for rows.Next() {
		var g, a string
		var s SongStruct
		if err := rows.Scan(&g, &a, &s.SongInfoID, &s.SongName, &s.ArtistName, &s.SongNumber, &s.IsMR, &s.IsLive,
			&s.Album, &s.MelonSongID, &s.LyricsVideoLink, &s.TJYoutubeLink); err != nil {
			return nil, errors.Wrap(err, "편집 차트 조회 실패")
		}
		if out[g] == nil {
			out[g] = map[string][]SongStruct{}
		}
		out[g][a] = append(out[g][a], s)
	}
	return out, errors.Wrap(rows.Err(), "편집 차트 조회 실패")
}

func withMembers(dataList []SongStruct, min int) []SongStruct {
	out := make([]SongStruct, 0, len(dataList))
	for _, s := range dataList {
		if s.Members >= min {
			out = append(out, s)
		}
	}
	return out
}

func fillFromPopular(top, popular []SongStruct, gender, ageGroup string) []SongStruct {
	have := map[int]bool{}
	for _, s := range top {
		have[s.SongInfoID] = true
	}
	for _, p := range popular {
		if len(top) >= chartSize {
			break
		}
		if have[p.SongInfoID] {
			continue
		}
		p.Gender, p.AgeGroup = null.StringFrom(gender), ageGroup
		top = append(top, p)
		have[p.SongInfoID] = true
	}
	return top
}

func updateData(dataList []SongStruct, row SongStruct, gender, ageGroup string) []SongStruct {
	for i := range dataList {
		if dataList[i].SongInfoID == row.SongInfoID {
			dataList[i].TotalScore += row.TotalScore
			dataList[i].Members += row.Members // 회원은 성별·나이 그룹 하나에만 속하므로 합이 곧 전체
			return dataList
		}
	}
	row.Gender = null.StringFrom(gender)
	row.AgeGroup = ageGroup
	return append(dataList, row)
}

func getTop20ByScore(dataList []SongStruct) []SongStruct {
	sort.SliceStable(dataList, func(i, j int) bool {
		if dataList[i].TotalScore != dataList[j].TotalScore {
			return dataList[i].TotalScore > dataList[j].TotalScore
		}
		return dataList[i].SongInfoID < dataList[j].SongInfoID
	})
	if len(dataList) > chartSize {
		return dataList[:chartSize]
	}
	return dataList
}

// 입력을 바꾸지 않고 순위 정보가 채워진 복사본을 돌려준다.
func addRankingInfo(currentData, previousData []SongStruct) []SongStruct {
	previousRanking := make(map[int]int, len(previousData))
	for _, item := range previousData {
		previousRanking[item.SongInfoID] = item.Ranking
	}
	out := make([]SongStruct, len(currentData))
	for idx, item := range currentData {
		item.Ranking = idx + 1
		if prevRank, ok := previousRanking[item.SongInfoID]; ok {
			item.RankingChange, item.New = prevRank-item.Ranking, 0
		} else {
			item.RankingChange, item.New = 0, 1
		}
		out[idx] = item
	}
	return out
}

func saveToRedis(ctx context.Context, rdb *redis.Client, baseKey string, data map[string]map[string][]SongStruct) error {
	for gender, byAge := range data {
		for ageGroup, items := range byAge {
			b, err := json.Marshal(items)
			if err != nil {
				return errors.Wrap(err, "차트 JSON 직렬화 실패")
			}
			key := fmt.Sprintf("%s_%s_%s", baseKey, gender, ageGroup)
			if err := rdb.Set(ctx, key, b, 4800*time.Second).Err(); err != nil {
				return errors.Wrapf(err, "차트 Redis 저장 실패: %s", key)
			}
		}
	}
	return nil
}

// 이전 시간대 차트. 키가 없거나 JSON이 깨졌으면 빈 목록으로 본다(전부 New).
func fetchChart(ctx context.Context, rdb *redis.Client, baseKey string) (map[string]map[string][]SongStruct, error) {
	out := map[string]map[string][]SongStruct{}
	for _, g := range chartGenders {
		out[g] = map[string][]SongStruct{}
		for _, a := range chartAgeGroups {
			key := fmt.Sprintf("%s_%s_%s", baseKey, g, a)
			v, err := rdb.Get(ctx, key).Result()
			if errors.Is(err, redis.Nil) {
				continue
			} else if err != nil {
				return nil, errors.Wrapf(err, "이전 차트 조회 실패: %s", key)
			}
			var items []SongStruct
			if err := json.Unmarshal([]byte(v), &items); err != nil {
				log.Printf("invalid JSON for key %s: %v", key, err)
				continue
			}
			out[g][a] = items
		}
	}
	return out, nil
}
