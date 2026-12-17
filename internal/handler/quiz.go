package handler

import (
	"SingSong-Server/internal/game"
	"SingSong-Server/internal/pkg"
	"database/sql"
	"errors"
	"math/rand"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
)

const rankingLimit = 50

// quizSetup: 로그인 확인 + 오늘 문제. 실패하면 응답까지 보내고 ok=false.
func quizSetup(c *gin.Context, db *sql.DB, now func() time.Time) (memberID int64, date string, qs []game.Question, ok bool) {
	id, _ := c.Get("memberId")
	memberID, _ = id.(int64)
	if memberID <= 0 {
		pkg.BaseResponse(c, http.StatusUnauthorized, "unauthorized", nil)
		return
	}
	date = game.KSTDate(now())
	qs, err := game.EnsureQuiz(c.Request.Context(), db, date, rand.New(rand.NewSource(now().UnixNano()))) // *rand.Rand is not goroutine-safe
	if errors.Is(err, game.ErrNoQuiz) {
		pkg.BaseResponse(c, http.StatusServiceUnavailable, "quiz unavailable", nil)
		return
	}
	if err != nil {
		quizFail(c, err)
		return
	}
	return memberID, date, qs, true
}

func quizFail(c *gin.Context, err error) {
	pkg.SendToSentryWithStack(c, err)
	pkg.BaseResponse(c, http.StatusInternalServerError, "error - "+err.Error(), nil)
}

// quizNo: :no 경로 값 1..5.
func quizNo(c *gin.Context) (int, bool) {
	no, err := strconv.Atoi(c.Param("no"))
	if err != nil || no < 1 || no > game.QuestionCount {
		pkg.BaseResponse(c, http.StatusBadRequest, "invalid question no", nil)
		return 0, false
	}
	return no, true
}

func remainingFrom(opened, now time.Time) int {
	return max(0, game.LimitMS-int(now.Sub(opened).Milliseconds()))
}

type QuizTodayResponse struct {
	Date     string `json:"date"`
	Opened   int    `json:"opened"`
	Answered int    `json:"answered"`
	Correct  int    `json:"correct"`
	Finished bool   `json:"finished"`
	Streak   int    `json:"streak"`
	Rank     int    `json:"rank"`
}

// QuizToday godoc
// @Summary 오늘의 퀴즈 진행 상태
// @Tags Quiz
// @Produce json
// @Success 200 {object} pkg.BaseResponseStruct{data=QuizTodayResponse} "성공"
// @Router /v1/quiz/today [get]
// @Security BearerAuth
func QuizToday(db *sql.DB, now func() time.Time) gin.HandlerFunc {
	return func(c *gin.Context) {
		memberID, date, _, ok := quizSetup(c, db, now)
		if !ok {
			return
		}
		ctx, t := c.Request.Context(), now()
		res := QuizTodayResponse{Date: date}
		var finished int
		if err := db.QueryRowContext(ctx, `select count(*), count(answered_at), count(*) filter (where correct),
				count(*) filter (where answered_at is not null or opened_at + interval '7 seconds' < $3)
			from quiz_answer where member_id = $1 and quiz_date = $2`, memberID, date, t).
			Scan(&res.Opened, &res.Answered, &res.Correct, &finished); err != nil {
			quizFail(c, err)
			return
		}
		res.Finished = finished == game.QuestionCount
		var err error
		if res.Streak, err = game.Streak(ctx, db, memberID, date, t); err != nil {
			quizFail(c, err)
			return
		}
		if res.Finished {
			_, me, err := game.Ranking(ctx, db, date, t, memberID, 0)
			if err != nil {
				quizFail(c, err)
				return
			}
			if me != nil {
				res.Rank = me.Rank
			}
		}
		pkg.BaseResponse(c, http.StatusOK, "success", res)
	}
}

type QuizOpenResponse struct {
	No          int      `json:"no"`
	Kind        string   `json:"kind"`
	Album       string   `json:"album"`
	Title       string   `json:"title"`
	Artist      string   `json:"artist"`
	Description string   `json:"description"`
	Options     []string `json:"options"`
	RemainingMS int      `json:"remainingMs"`
}

// QuizOpen godoc
// @Summary 퀴즈 문제 열기 (서버가 연 시각을 기록)
// @Tags Quiz
// @Produce json
// @Param no path int true "문제 번호 1..5"
// @Success 200 {object} pkg.BaseResponseStruct{data=QuizOpenResponse} "성공"
// @Router /v1/quiz/today/questions/{no}/open [post]
// @Security BearerAuth
func QuizOpen(db *sql.DB, now func() time.Time) gin.HandlerFunc {
	return func(c *gin.Context) {
		no, ok := quizNo(c)
		if !ok {
			return
		}
		memberID, date, qs, ok := quizSetup(c, db, now)
		if !ok {
			return
		}
		ctx, t := c.Request.Context(), now()
		var opened sql.NullTime
		var count int
		if err := db.QueryRowContext(ctx, `select count(*), max(opened_at) filter (where question_no = $3)
			from quiz_answer where member_id = $1 and quiz_date = $2`, memberID, date, no).Scan(&count, &opened); err != nil {
			quizFail(c, err)
			return
		}
		if !opened.Valid {
			if no != count+1 {
				pkg.BaseResponse(c, http.StatusConflict, "previous question not opened", nil)
				return
			}
			// 동시 요청이면 먼저 들어간 opened_at이 남는다.
			if _, err := db.ExecContext(ctx, `insert into quiz_answer (member_id, quiz_date, question_no, opened_at) values ($1,$2,$3,$4) on conflict do nothing`, memberID, date, no, t); err != nil {
				quizFail(c, err)
				return
			}
			if err := db.QueryRowContext(ctx, `select opened_at from quiz_answer where member_id=$1 and quiz_date=$2 and question_no=$3`, memberID, date, no).Scan(&opened); err != nil {
				quizFail(c, err)
				return
			}
		}
		q := qs[no-1]
		out := QuizOpenResponse{No: no, Kind: q.Kind, Options: q.Options, RemainingMS: remainingFrom(opened.Time, t)}
		switch q.Kind {
		case "cover":
			out.Album = q.Album
		case "year":
			out.Album, out.Title, out.Artist = q.Album, q.Title, q.Artist
		default:
			out.Description = q.Description
		}
		pkg.BaseResponse(c, http.StatusOK, "success", out)
	}
}

type QuizAnswerRequest struct {
	Choice *int `json:"choice"`
}

type QuizAnswerResponse struct {
	Correct     bool `json:"correct"`
	Answer      int  `json:"answer"`
	ElapsedMS   int  `json:"elapsedMs"`
	RemainingMS int  `json:"remainingMs"`
}

// QuizAnswer godoc
// @Summary 퀴즈 답하기 (첫 답만 인정, 시간은 서버 기준)
// @Tags Quiz
// @Accept json
// @Produce json
// @Param no path int true "문제 번호 1..5"
// @Param body body QuizAnswerRequest true "choice 0..3, -1 = 시간 초과"
// @Success 200 {object} pkg.BaseResponseStruct{data=QuizAnswerResponse} "성공"
// @Router /v1/quiz/today/questions/{no}/answer [post]
// @Security BearerAuth
func QuizAnswer(db *sql.DB, now func() time.Time) gin.HandlerFunc {
	return func(c *gin.Context) {
		no, ok := quizNo(c)
		if !ok {
			return
		}
		var req QuizAnswerRequest
		if err := c.ShouldBindJSON(&req); err != nil || req.Choice == nil || *req.Choice < -1 || *req.Choice > 3 {
			pkg.BaseResponse(c, http.StatusBadRequest, "invalid choice", nil)
			return
		}
		memberID, date, qs, ok := quizSetup(c, db, now)
		if !ok {
			return
		}
		ctx, t := c.Request.Context(), now()
		var opened time.Time
		err := db.QueryRowContext(ctx, `select opened_at from quiz_answer where member_id=$1 and quiz_date=$2 and question_no=$3`, memberID, date, no).Scan(&opened)
		if errors.Is(err, sql.ErrNoRows) {
			pkg.BaseResponse(c, http.StatusConflict, "question not opened", nil)
			return
		}
		if err != nil {
			quizFail(c, err)
			return
		}
		inTime, rem := game.Judge(opened, t)
		correct := inTime && *req.Choice == qs[no-1].Answer
		if !correct {
			rem = 0
		}
		// 첫 답만: answered_at이 비어 있을 때만 기록하고, 응답은 저장된 값에서 읽는다.
		if _, err := db.ExecContext(ctx, `update quiz_answer set answered_at=$4, choice=$5, correct=$6, remaining_ms=$7
			where member_id=$1 and quiz_date=$2 and question_no=$3 and answered_at is null`, memberID, date, no, t, *req.Choice, correct, rem); err != nil {
			quizFail(c, err)
			return
		}
		var out QuizAnswerResponse
		var answered time.Time
		if err := db.QueryRowContext(ctx, `select correct, remaining_ms, opened_at, answered_at from quiz_answer where member_id=$1 and quiz_date=$2 and question_no=$3`,
			memberID, date, no).Scan(&out.Correct, &out.RemainingMS, &opened, &answered); err != nil {
			quizFail(c, err)
			return
		}
		out.Answer, out.ElapsedMS = qs[no-1].Answer, int(answered.Sub(opened).Milliseconds())
		pkg.BaseResponse(c, http.StatusOK, "success", out)
	}
}

type QuizRankingResponse struct {
	Top []game.RankRow `json:"top"`
	Me  *game.RankRow  `json:"me"`
}

// QuizRanking godoc
// @Summary 오늘의 퀴즈 순위
// @Tags Quiz
// @Produce json
// @Success 200 {object} pkg.BaseResponseStruct{data=QuizRankingResponse} "성공"
// @Router /v1/quiz/today/ranking [get]
// @Security BearerAuth
func QuizRanking(db *sql.DB, now func() time.Time) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, _ := c.Get("memberId")
		memberID, _ := id.(int64)
		if memberID <= 0 {
			pkg.BaseResponse(c, http.StatusUnauthorized, "unauthorized", nil)
			return
		}
		t := now()
		top, me, err := game.Ranking(c.Request.Context(), db, game.KSTDate(t), t, memberID, rankingLimit)
		if err != nil {
			quizFail(c, err)
			return
		}
		pkg.BaseResponse(c, http.StatusOK, "success", QuizRankingResponse{Top: top, Me: me})
	}
}
