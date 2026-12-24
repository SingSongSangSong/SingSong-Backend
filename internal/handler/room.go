package handler

import (
	"cmp"
	"fmt"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/gin-gonic/gin"
)

// 코노 방의 규칙. HTTP와 DB는 roomWeb.go에 있고, 여기는 상태 하나를 고치는 일만 한다.

const (
	roomPeopleMax   = 12
	roomSongsMax    = 100
	roomReadyFor    = 60 * time.Second // 이 안에 시작을 안 누르면 순서 정하기를 접는다
	roomTapFor      = 10 * time.Second // 초록불 뒤 결과를 기다리는 시간
	roomHostID      = 1
	roomShortestDay = 3 * time.Hour
)

// roomError is a refusal whose text the page shows as is.
type roomError string

func (e roomError) Error() string { return string(e) }

type roomPerson struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
	Key  string `json:"key"` // 쿠키 값. 응답에 넣지 않는다
	Out  bool   `json:"out,omitempty"`
}

type roomSong struct {
	ID     int    `json:"id"`
	SongID int64  `json:"songId"`
	Number int    `json:"number"`
	Name   string `json:"name"`
	Singer string `json:"singer"`
	By     int    `json:"by"`
	Booked bool   `json:"booked,omitempty"`
}

type roomRank struct {
	Person int    `json:"person"`
	Ms     int    `json:"ms"`
	How    string `json:"how"` // ok, early(부정 출발), none(결과가 안 옴), random(그냥 섞기)
}

// roomGame is the one game a room can have at a time. Kind order: ready → run → done. Kind mission: vote → done.
type roomGame struct {
	ID      int          `json:"id"`
	Kind    string       `json:"kind"`
	Phase   string       `json:"phase"`
	At      time.Time    `json:"at"` // 이 단계가 시작된 때
	Ready   []int        `json:"ready,omitempty"`
	DelayMs int          `json:"delayMs,omitempty"`
	Taps    map[int]int  `json:"taps"` // 음수는 부정 출발. 빈 채로도 저장해야 다시 읽은 뒤 쓸 수 있다
	Ranks   []roomRank   `json:"ranks,omitempty"`
	Target  int          `json:"target,omitempty"`
	Text    string       `json:"text,omitempty"`
	Votes   map[int]bool `json:"votes"`
	OK      bool         `json:"ok,omitempty"`
	Penalty string       `json:"penalty,omitempty"`
}

type roomState struct {
	LastID     int          `json:"lastId"`
	People     []roomPerson `json:"people"`
	Songs      []roomSong   `json:"songs"`
	Order      []int        `json:"order"`
	Game       *roomGame    `json:"game,omitempty"`
	OrderGames int          `json:"orderGames"`
	Missions   int          `json:"missions"`
}

type roomAct struct {
	Type   string `json:"type"`
	ID     int    `json:"id"`
	SongID int64  `json:"songId"`
	On     bool   `json:"on"`
	Game   int    `json:"game"`
	Ms     int    `json:"ms"`
	To     int    `json:"to"`
}

// 청소년도 쓴다: 만지거나 놀리는 것, 술 이야기는 넣지 않는다.
var roomMissions = []string{
	"후렴은 옆 사람 보면서 부르기",
	"1절은 앉아서, 2절은 일어나서 부르기",
	"두 키 올려서 부르기",
	"두 키 내려서 부르기",
	"후렴마다 마이크 잡는 손 바꾸기",
	"한 소절씩 옆 사람과 번갈아 부르기",
	"눈 감고 1절 부르기",
	"뮤지컬 배우처럼 부르기",
	"트로트처럼 꺾어서 부르기",
	"1절은 속삭이듯이 부르기",
	"후렴에서 모두 따라 부르게 만들기",
	"간주 동안 콘서트 온 가수처럼 인사하기",
	"마지막 소절 최대한 길게 끌기",
	"노래가 끝나면 1위 수상 소감 말하기",
	"후렴 내내 박수 치면서 부르기",
	"로봇처럼 움직이면서 부르기",
	"가사 한 군데를 친구 이름으로 바꿔 부르기",
	"끝까지 웃지 않고 부르기",
	"뮤직비디오 주인공처럼 표정 연기하기",
	"아나운서처럼 곡을 소개하고 시작하기",
}

// 앱 party.ts의 PENALTIES에서 "면제!"를 뺀 것
var roomPenalties = []string{
	"음료수 쏘기",
	"옆 사람 선곡 부르기",
	"다음 곡 바로 부르기",
	"고음 곡 도전",
	"춤추며 1절 부르기",
	"애교 한 번",
	"트로트 한 곡",
}

// newRoomState seats the host as person 1. The seat has no cookie until the host's page joins.
func newRoomState(hostName string) *roomState {
	return &roomState{LastID: roomHostID, People: []roomPerson{{ID: roomHostID, Name: hostName}}, Songs: []roomSong{}, Order: []int{}}
}

func (s *roomState) nextID() int { s.LastID++; return s.LastID }

func (s *roomState) person(key string) *roomPerson {
	if key == "" {
		return nil
	}
	i := slices.IndexFunc(s.People, func(p roomPerson) bool { return p.Key == key })
	if i < 0 {
		return nil
	}
	return &s.People[i]
}

// inRoom lists the ids of everyone who has not been kicked.
func (s *roomState) inRoom() []int {
	ids := []int{}
	for _, p := range s.People {
		if !p.Out {
			ids = append(ids, p.ID)
		}
	}
	return ids
}

// join seats the cookie's owner and returns their id. The same phone gets its own seat back.
func (s *roomState) join(key, name string, asHost bool) (int, error) {
	if asHost {
		if p := s.person(key); p != nil && p.ID != roomHostID {
			p.Key, p.Out = "", true // 친구로 들어왔던 폰: 옛 자리는 비우고 넣은 곡의 이름만 남긴다
		}
		s.People[0].Key = key
		return roomHostID, nil
	}
	if p := s.person(key); p != nil {
		if p.Out {
			return 0, roomError("이 방에는 들어갈 수 없어요")
		}
		return p.ID, nil
	}
	if name == "" {
		return 0, roomError("이름을 넣어 주세요")
	}
	if len(s.inRoom()) >= roomPeopleMax {
		return 0, roomError(fmt.Sprintf("방이 꽉 찼어요 (%d명)", roomPeopleMax))
	}
	p := roomPerson{ID: s.nextID(), Name: s.freeName(name), Key: key}
	s.People = append(s.People, p)
	return p.ID, nil
}

// freeName adds a number when the name is taken: 민수, 민수2, 민수3.
func (s *roomState) freeName(name string) string {
	taken := func(n string) bool {
		return slices.ContainsFunc(s.People, func(p roomPerson) bool { return p.Name == n })
	}
	out := name
	for i := 2; taken(out); i++ {
		tail, letters := fmt.Sprint(i), []rune(name)
		out = string(letters[:min(len(letters), webNameMax-len(tail))]) + tail
	}
	return out
}

func (s *roomState) playing() bool { return s.Game != nil && s.Game.Phase != "done" }

func (s *roomState) busyText() error {
	if s.Game.Kind == "mission" {
		return roomError("미션이 끝나면 할 수 있어요")
	}
	return roomError("순서 정하기가 끝나면 할 수 있어요")
}

// act applies one person's action. song is filled in only for "add".
// Actions on a game carry its id; one that arrives after that game is over changes nothing.
func (s *roomState) act(me int, a roomAct, song *roomSong, now time.Time) error {
	switch a.Type {
	case "add":
		if i := slices.IndexFunc(s.Songs, func(x roomSong) bool { return x.SongID == song.SongID }); i >= 0 {
			return roomError("이미 있어요")
		}
		if len(s.Songs) >= roomSongsMax {
			return roomError(fmt.Sprintf("%d곡까지 넣을 수 있어요", roomSongsMax))
		}
		song.ID, song.By = s.nextID(), me
		s.Songs = append(s.Songs, *song)
		return nil
	case "remove", "book":
		i := slices.IndexFunc(s.Songs, func(x roomSong) bool { return x.ID == a.ID })
		if i < 0 {
			return nil
		}
		if a.Type == "book" {
			s.Songs[i].Booked = a.On
			return nil
		}
		if s.Songs[i].By != me && me != roomHostID {
			return roomError("내가 넣은 곡만 뺄 수 있어요")
		}
		s.Songs = slices.Delete(s.Songs, i, i+1)
		return nil
	case "order":
		if s.playing() {
			if s.Game.Phase != "ready" {
				return s.busyText()
			}
			s.setReady(me, true)
			s.Game.At = now
			return nil
		}
		s.Game = &roomGame{ID: s.nextID(), Kind: "order", Phase: "ready", At: now, Ready: []int{me}}
		return nil
	case "mission":
		if a.Game != 0 && (s.Game == nil || s.Game.ID != a.Game) {
			return nil // 다른 사람이 먼저 눌렀다
		}
		return s.drawMission(a.To, now)
	case "kick":
		return s.kick(me, a.To)
	case "ready", "start", "shuffle", "tap", "vote", "result", "close":
		if s.Game == nil || s.Game.ID != a.Game {
			return nil
		}
		return s.gameAct(me, a, now)
	}
	return roomError("잘못된 요청이에요")
}

func (s *roomState) gameAct(me int, a roomAct, now time.Time) error {
	g := s.Game
	switch {
	case a.Type == "close" && g.Phase != "run":
		s.Game = nil
	case a.Type == "ready" && g.Phase == "ready":
		if s.setReady(me, a.On); a.On {
			g.At = now
		}
	case a.Type == "start" && g.Phase == "ready":
		if len(g.Ready) < 2 {
			return roomError("2명부터 할 수 있어요")
		}
		g.Phase, g.At, g.DelayMs, g.Taps = "run", now, 2000+rand.IntN(3001), map[int]int{}
	case a.Type == "shuffle" && g.Phase == "ready":
		s.Order = s.inRoom()
		rand.Shuffle(len(s.Order), func(i, j int) { s.Order[i], s.Order[j] = s.Order[j], s.Order[i] })
		for _, id := range s.Order {
			g.Ranks = append(g.Ranks, roomRank{Person: id, How: "random"})
		}
		s.finishOrder()
	case a.Type == "tap" && g.Phase == "run":
		if _, tapped := g.Taps[me]; tapped || !slices.Contains(g.Ready, me) {
			return nil
		}
		g.Taps[me] = min(a.Ms, int(roomTapFor.Milliseconds()))
		s.endIfAllTapped()
	case a.Type == "vote" && g.Phase == "vote":
		if me == g.Target {
			return roomError("미션을 받은 사람은 투표할 수 없어요")
		}
		g.Votes[me] = a.On
		if !slices.ContainsFunc(s.inRoom(), func(id int) bool { _, voted := g.Votes[id]; return id != g.Target && !voted }) {
			s.finishMission()
		}
	case a.Type == "result" && g.Phase == "vote":
		s.finishMission()
	}
	return nil
}

// setReady folds the game when nobody is left to play it.
func (s *roomState) setReady(id int, on bool) {
	g := s.Game
	g.Ready = slices.DeleteFunc(g.Ready, func(x int) bool { return x == id })
	if on {
		g.Ready = append(g.Ready, id)
	}
	if len(g.Ready) == 0 {
		s.Game = nil
	}
}

func (s *roomState) endIfAllTapped() {
	if len(s.Game.Taps) >= len(s.Game.Ready) {
		s.rankTaps()
	}
}

// rankTaps orders the players: fastest first, then false starts, then those whose tap never came. Ties are random.
func (s *roomState) rankTaps() {
	g := s.Game
	place := map[string]int{"ok": 0, "early": 1, "none": 2}
	for _, id := range g.Ready {
		ms, tapped := g.Taps[id]
		switch {
		case !tapped:
			g.Ranks = append(g.Ranks, roomRank{Person: id, How: "none"})
		case ms < 0:
			g.Ranks = append(g.Ranks, roomRank{Person: id, How: "early"})
		default:
			g.Ranks = append(g.Ranks, roomRank{Person: id, Ms: ms, How: "ok"})
		}
	}
	rand.Shuffle(len(g.Ranks), func(i, j int) { g.Ranks[i], g.Ranks[j] = g.Ranks[j], g.Ranks[i] })
	slices.SortStableFunc(g.Ranks, func(a, b roomRank) int {
		return cmp.Or(place[a.How]-place[b.How], a.Ms-b.Ms)
	})
	s.Order = []int{}
	for _, r := range g.Ranks {
		s.Order = append(s.Order, r.Person)
	}
	s.finishOrder()
}

func (s *roomState) finishOrder() {
	s.Game.Phase = "done"
	s.OrderGames++
}

func (s *roomState) drawMission(to int, now time.Time) error {
	last := ""
	if s.playing() {
		if s.Game.Kind != "mission" || len(s.Game.Votes) > 0 {
			return s.busyText()
		}
		last = s.Game.Text // 다시 뽑기
	}
	people := s.inRoom()
	if to == 0 {
		to = people[rand.IntN(len(people))]
	} else if !slices.Contains(people, to) {
		return roomError("방에 없는 사람이에요")
	}
	text := last
	for text == last {
		text = roomMissions[rand.IntN(len(roomMissions))]
	}
	s.Game = &roomGame{ID: s.nextID(), Kind: "mission", Phase: "vote", At: now, Target: to, Text: text, Votes: map[int]bool{}}
	return nil
}

// finishMission counts the votes; a tie, or no votes, is a success.
func (s *roomState) finishMission() {
	g := s.Game
	yes := 0
	for _, ok := range g.Votes {
		if ok {
			yes++
		}
	}
	g.Phase, g.OK = "done", yes*2 >= len(g.Votes)
	if !g.OK {
		g.Penalty = roomPenalties[rand.IntN(len(roomPenalties))]
	}
	s.Missions++
}

func (s *roomState) kick(me, id int) error {
	if me != roomHostID {
		return roomError("방 연 사람만 할 수 있어요")
	}
	if id == roomHostID || !slices.Contains(s.inRoom(), id) {
		return roomError("방에 없는 사람이에요")
	}
	i := slices.IndexFunc(s.People, func(p roomPerson) bool { return p.ID == id })
	s.People[i].Out = true
	s.Order = slices.DeleteFunc(s.Order, func(x int) bool { return x == id })
	switch g := s.Game; {
	case !s.playing():
	case g.Kind == "mission" && g.Target == id:
		s.Game = nil
	case g.Kind == "mission":
		delete(g.Votes, id)
	default:
		delete(g.Taps, id)
		if s.setReady(id, false); s.Game != nil && g.Phase == "run" {
			s.endIfAllTapped()
		}
	}
	return nil
}

func (s *roomState) deadline() (time.Time, bool) {
	if !s.playing() || s.Game.Kind != "order" {
		return time.Time{}, false
	}
	if s.Game.Phase == "ready" {
		return s.Game.At.Add(roomReadyFor), true
	}
	return s.Game.At.Add(time.Duration(s.Game.DelayMs)*time.Millisecond + roomTapFor), true
}

// due reports whether the game ran out of time. Nothing runs in the background: the next request calls settle.
func (s *roomState) due(now time.Time) bool {
	at, ok := s.deadline()
	return ok && !now.Before(at)
}

func (s *roomState) settle(now time.Time) {
	if !s.due(now) {
		return
	}
	if s.Game.Phase == "ready" {
		s.Game = nil
		return
	}
	s.rankTaps()
}

// view is what one person's page may see. me is 0 for someone looking at a closed room without a seat:
// anyone with the link can, so they get the songs but nobody's name.
func (s *roomState) view(me int, closed bool) gin.H {
	names := map[int]string{}
	people, songs := []gin.H{}, []gin.H{}
	for _, p := range s.People {
		if me == 0 {
			break
		}
		names[p.ID] = p.Name
		if !p.Out {
			people = append(people, gin.H{"id": p.ID, "name": p.Name})
		}
	}
	for _, x := range s.Songs {
		songs = append(songs, gin.H{"id": x.ID, "songId": x.SongID, "number": x.Number, "name": x.Name, "singer": x.Singer,
			"by": names[x.By], "mine": x.By == me, "booked": x.Booked})
	}
	order := []string{}
	for _, id := range s.Order {
		if me != 0 {
			order = append(order, names[id])
		}
	}
	out := gin.H{"me": me, "host": me == roomHostID, "people": people, "songs": songs, "order": order, "closed": closed, "game": nil}
	if g := s.Game; g != nil && !closed {
		tapped, voted, yes := []int{}, []int{}, 0
		for id := range g.Taps {
			tapped = append(tapped, id)
		}
		for id, ok := range g.Votes {
			voted = append(voted, id)
			if ok {
				yes++
			}
		}
		game := gin.H{"id": g.ID, "kind": g.Kind, "phase": g.Phase, "ready": g.Ready, "delayMs": g.DelayMs, "tapped": tapped,
			"ranks": g.Ranks, "target": g.Target, "targetName": names[g.Target], "text": g.Text, "voted": voted}
		if g.Phase == "done" { // 투표가 끝나기 전에는 몇 대 몇인지 보이지 않는다
			game["ok"], game["penalty"], game["yes"], game["no"] = g.OK, g.Penalty, yes, len(voted)-yes
		}
		out["game"] = game
	}
	return out
}

// roomClosesAt is the next 06:00 in Korea, or the one after when that is less than 3 hours away.
func roomClosesAt(now time.Time) time.Time {
	k := now.In(konoKST)
	six := time.Date(k.Year(), k.Month(), k.Day(), 6, 0, 0, 0, konoKST)
	for six.Sub(k) < roomShortestDay {
		six = six.AddDate(0, 0, 1)
	}
	return six
}
