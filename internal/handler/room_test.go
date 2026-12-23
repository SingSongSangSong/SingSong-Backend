package handler

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var roomNow = time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC) // KST 21:00

// newTestRoom: 방 연 선우(1)와 차례로 들어온 사람들. 쿠키 값은 "k"+id.
func newTestRoom(t *testing.T, names ...string) *roomState {
	t.Helper()
	s := newRoomState("선우")
	_, err := s.join("k1", "", true)
	require.NoError(t, err)
	for i, n := range names {
		id, err := s.join(fmt.Sprintf("k%d", i+2), n, false)
		require.NoError(t, err)
		require.Equal(t, i+2, id)
	}
	return s
}

// do acts on the room as it comes back from the database, the way every request does.
func do(s *roomState, me int, a roomAct) error {
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	*s = roomState{}
	if err := json.Unmarshal(raw, s); err != nil {
		return err
	}
	return s.act(me, a, nil, roomNow)
}

func addTo(s *roomState, me int, songID int64) error {
	return s.act(me, roomAct{Type: "add"}, &roomSong{SongID: songID, Number: int(songID), Name: fmt.Sprint("곡", songID)}, roomNow)
}

func isRoomError(t *testing.T, err error, text string) {
	t.Helper()
	assert.Equal(t, roomError(text), err)
}

func TestRoomJoinNames(t *testing.T) {
	s := newTestRoom(t, "민수", "민수")
	assert.Equal(t, "민수", s.People[1].Name)
	assert.Equal(t, "민수2", s.People[2].Name)

	id, err := s.join("k2", "딴이름", false)
	require.NoError(t, err)
	assert.Equal(t, 2, id, "same phone is the same person")
	assert.Equal(t, "민수", s.People[1].Name)

	_, err = s.join("new", "", false)
	isRoomError(t, err, "이름을 넣어 주세요")

	_, err = s.join("l1", "여덟글자이름이다", false)
	require.NoError(t, err)
	_, err = s.join("l2", "여덟글자이름이다", false)
	require.NoError(t, err)
	assert.Equal(t, "여덟글자이름이2", s.People[4].Name, "still 8 letters")

	for len(s.People) < 12 {
		_, err = s.join(fmt.Sprint("x", len(s.People)), "손님", false)
		require.NoError(t, err)
	}
	_, err = s.join("late", "늦은이", false)
	isRoomError(t, err, "방이 꽉 찼어요 (12명)")
}

func TestRoomHostSeat(t *testing.T) {
	s := newTestRoom(t, "민수")
	id, err := s.join("other-browser", "", true)
	require.NoError(t, err)
	assert.Equal(t, 1, id)
	assert.Nil(t, s.person("k1"), "the old browser gives up the seat")

	// 친구로 들어왔던 폰이 방 연 사람으로 들어오면 자리가 하나만 남는다
	id, err = s.join("k2", "", true)
	require.NoError(t, err)
	assert.Equal(t, 1, id)
	assert.Equal(t, 1, s.person("k2").ID)
}

func TestRoomSongs(t *testing.T) {
	s := newTestRoom(t, "민수", "지은")
	require.NoError(t, addTo(s, 2, 10))
	isRoomError(t, addTo(s, 3, 10), "이미 있어요")
	require.NoError(t, addTo(s, 3, 11))
	song := s.Songs[0].ID

	isRoomError(t, do(s, 3, roomAct{Type: "remove", ID: song}), "내가 넣은 곡만 뺄 수 있어요")
	require.NoError(t, do(s, 3, roomAct{Type: "book", ID: song, On: true}))
	assert.True(t, s.Songs[0].Booked)
	require.NoError(t, do(s, 2, roomAct{Type: "book", ID: song}))
	assert.False(t, s.Songs[0].Booked)

	require.NoError(t, do(s, 2, roomAct{Type: "remove", ID: song}))
	require.NoError(t, do(s, 2, roomAct{Type: "remove", ID: song}), "already gone")
	require.NoError(t, do(s, 1, roomAct{Type: "remove", ID: s.Songs[0].ID}), "host removes any")
	assert.Empty(t, s.Songs)

	for i := range 100 {
		require.NoError(t, addTo(s, 1, int64(100+i)))
	}
	isRoomError(t, addTo(s, 1, 999), "100곡까지 넣을 수 있어요")
}

// orderGame opens a game with the given people ready and starts it.
func orderGame(t *testing.T, s *roomState, ids ...int) int {
	t.Helper()
	require.NoError(t, do(s, ids[0], roomAct{Type: "order"}))
	g := s.Game.ID
	for _, id := range ids[1:] {
		require.NoError(t, do(s, id, roomAct{Type: "ready", Game: g, On: true}))
	}
	require.NoError(t, do(s, ids[0], roomAct{Type: "start", Game: g}))
	assert.GreaterOrEqual(t, s.Game.DelayMs, 2000)
	assert.LessOrEqual(t, s.Game.DelayMs, 5000)
	return g
}

func TestOrderGame(t *testing.T) {
	s := newTestRoom(t, "민수", "지은", "철수")
	require.NoError(t, do(s, 1, roomAct{Type: "order"}))
	g := s.Game.ID
	isRoomError(t, do(s, 1, roomAct{Type: "start", Game: g}), "2명부터 할 수 있어요")
	require.NoError(t, do(s, 2, roomAct{Type: "order"}), "someone else opening it just joins")
	assert.Equal(t, g, s.Game.ID)
	assert.ElementsMatch(t, []int{1, 2}, s.Game.Ready)
	require.NoError(t, do(s, 2, roomAct{Type: "ready", Game: g}))
	assert.Equal(t, []int{1}, s.Game.Ready)
	require.NoError(t, do(s, 1, roomAct{Type: "close", Game: g}))
	assert.Nil(t, s.Game)

	g = orderGame(t, s, 1, 2, 3)
	require.NoError(t, do(s, 1, roomAct{Type: "tap", Game: g, Ms: -1}))
	require.NoError(t, do(s, 2, roomAct{Type: "tap", Game: g, Ms: 300}))
	require.NoError(t, do(s, 2, roomAct{Type: "tap", Game: g, Ms: 1}), "second tap is ignored")
	require.NoError(t, do(s, 4, roomAct{Type: "tap", Game: g, Ms: 1}), "not playing")
	assert.Equal(t, "run", s.Game.Phase)
	require.NoError(t, do(s, 3, roomAct{Type: "tap", Game: g, Ms: 210}))
	assert.Equal(t, "done", s.Game.Phase)
	assert.Equal(t, []roomRank{{3, 210, "ok"}, {2, 300, "ok"}, {1, 0, "early"}}, s.Game.Ranks)
	assert.Equal(t, []int{3, 2, 1}, s.Order)
	assert.Equal(t, 1, s.OrderGames)

	require.NoError(t, do(s, 4, roomAct{Type: "order"}), "a finished game makes room for the next")
	require.NoError(t, do(s, 4, roomAct{Type: "shuffle", Game: s.Game.ID}))
	assert.ElementsMatch(t, []int{1, 2, 3, 4}, s.Order)
	assert.Equal(t, "done", s.Game.Phase)
}

func TestOrderGameDeadline(t *testing.T) {
	s := newTestRoom(t, "민수", "지은")
	require.NoError(t, do(s, 1, roomAct{Type: "order"}))
	assert.False(t, s.due(roomNow.Add(59*time.Second)))
	assert.True(t, s.due(roomNow.Add(61*time.Second)))
	s.settle(roomNow.Add(61 * time.Second))
	assert.Nil(t, s.Game, "nobody started")

	g := orderGame(t, s, 1, 2, 3)
	require.NoError(t, do(s, 2, roomAct{Type: "tap", Game: g, Ms: -1}))
	require.NoError(t, do(s, 3, roomAct{Type: "tap", Game: g, Ms: 400}))
	end := roomNow.Add(time.Duration(s.Game.DelayMs)*time.Millisecond + 10*time.Second)
	assert.False(t, s.due(end.Add(-time.Millisecond)))
	require.True(t, s.due(end))
	s.settle(end)
	assert.Equal(t, []roomRank{{3, 400, "ok"}, {2, 0, "early"}, {1, 0, "none"}}, s.Game.Ranks)
	assert.False(t, s.due(end.Add(time.Hour)))
}

func TestStaleGameActIsIgnored(t *testing.T) {
	s := newTestRoom(t, "민수")
	old := orderGame(t, s, 1, 2)
	for _, id := range []int{1, 2} {
		require.NoError(t, do(s, id, roomAct{Type: "tap", Game: old, Ms: 100 * id}))
	}
	orderGame(t, s, 1, 2)
	for _, typ := range []string{"tap", "ready", "start", "shuffle", "vote", "result", "close"} {
		require.NoError(t, do(s, 1, roomAct{Type: typ, Game: old}), typ)
	}
	assert.Equal(t, "run", s.Game.Phase)
	assert.Empty(t, s.Game.Taps)
}

func TestMission(t *testing.T) {
	s := newTestRoom(t, "민수", "지은")
	require.NoError(t, do(s, 1, roomAct{Type: "mission", To: 2}))
	first, g := s.Game.Text, s.Game.ID
	assert.Contains(t, roomMissions, first)
	require.NoError(t, do(s, 3, roomAct{Type: "mission", To: 2}), "redraw before anyone votes")
	assert.NotEqual(t, first, s.Game.Text)
	assert.NotEqual(t, g, s.Game.ID)
	g = s.Game.ID

	isRoomError(t, do(s, 2, roomAct{Type: "vote", Game: g, On: true}), "미션을 받은 사람은 투표할 수 없어요")
	require.NoError(t, do(s, 1, roomAct{Type: "vote", Game: g, On: false}))
	isRoomError(t, do(s, 1, roomAct{Type: "mission", To: 3}), "미션이 끝나면 할 수 있어요")
	require.NoError(t, do(s, 3, roomAct{Type: "vote", Game: g, On: true}))
	assert.Equal(t, "done", s.Game.Phase, "everyone voted")
	assert.True(t, s.Game.OK, "a tie is a success")
	assert.Empty(t, s.Game.Penalty)
	assert.Equal(t, 1, s.Missions)

	require.NoError(t, do(s, 1, roomAct{Type: "mission"}))
	target := s.Game.Target
	assert.Contains(t, []int{1, 2, 3}, target)
	voter := target%3 + 1
	require.NoError(t, do(s, voter, roomAct{Type: "vote", Game: s.Game.ID}))
	require.NoError(t, do(s, target, roomAct{Type: "result", Game: s.Game.ID}))
	assert.False(t, s.Game.OK)
	assert.Contains(t, roomPenalties, s.Game.Penalty)

	require.NoError(t, do(s, 1, roomAct{Type: "mission", To: 3}))
	require.NoError(t, do(s, 1, roomAct{Type: "close", Game: s.Game.ID}), "nobody has to vote")
	assert.Nil(t, s.Game)
	isRoomError(t, do(s, 1, roomAct{Type: "mission", To: 99}), "방에 없는 사람이에요")
}

func TestOneGameAtATime(t *testing.T) {
	s := newTestRoom(t, "민수")
	require.NoError(t, do(s, 1, roomAct{Type: "order"}))
	isRoomError(t, do(s, 2, roomAct{Type: "mission"}), "순서 정하기가 끝나면 할 수 있어요")
	g := s.Game.ID
	require.NoError(t, do(s, 2, roomAct{Type: "ready", Game: g, On: true}))
	require.NoError(t, do(s, 1, roomAct{Type: "start", Game: g}))
	isRoomError(t, do(s, 1, roomAct{Type: "order"}), "순서 정하기가 끝나면 할 수 있어요")
	require.NoError(t, do(s, 1, roomAct{Type: "close", Game: g}))
	assert.NotNil(t, s.Game, "a running game cannot be closed")
}

func TestKick(t *testing.T) {
	s := newTestRoom(t, "민수", "지은")
	require.NoError(t, addTo(s, 2, 10))
	isRoomError(t, do(s, 2, roomAct{Type: "kick", To: 3}), "방 연 사람만 할 수 있어요")
	isRoomError(t, do(s, 1, roomAct{Type: "kick", To: 1}), "방에 없는 사람이에요")

	g := orderGame(t, s, 1, 2, 3)
	require.NoError(t, do(s, 1, roomAct{Type: "tap", Game: g, Ms: 200}))
	require.NoError(t, do(s, 3, roomAct{Type: "tap", Game: g, Ms: 100}))
	require.NoError(t, do(s, 1, roomAct{Type: "kick", To: 2}))
	assert.Equal(t, "done", s.Game.Phase, "nobody left to wait for")
	assert.Equal(t, []int{3, 1}, s.Order)
	assert.Len(t, s.Songs, 1, "their songs stay")

	_, err := s.join("k2", "민수", false)
	isRoomError(t, err, "이 방에는 들어갈 수 없어요")

	require.NoError(t, do(s, 1, roomAct{Type: "mission", To: 3}))
	require.NoError(t, do(s, 1, roomAct{Type: "kick", To: 3}))
	assert.Nil(t, s.Game)
	assert.Equal(t, []int{1}, s.Order)
}

func TestRoomBadAct(t *testing.T) {
	isRoomError(t, do(newTestRoom(t), 1, roomAct{Type: "nope"}), "잘못된 요청이에요")
}

func TestRoomClosesAt(t *testing.T) {
	at := func(day, h, m int) time.Time { return time.Date(2026, 12, day, h, m, 0, 0, konoKST) }
	for _, c := range [][2]time.Time{
		{at(23, 21, 0), at(24, 6, 0)},
		{at(23, 6, 0), at(24, 6, 0)},
		{at(23, 3, 0), at(23, 6, 0)},
		{at(23, 5, 30), at(24, 6, 0)},
	} {
		assert.True(t, c[1].Equal(roomClosesAt(c[0].UTC())), "%v → %v", c[0], roomClosesAt(c[0]))
	}
}

func TestRoomViewHidesKeys(t *testing.T) {
	s := newRoomState("선우")
	_, err := s.join("secret-host", "", true)
	require.NoError(t, err)
	_, err = s.join("secret-friend", "민수", false)
	require.NoError(t, err)
	require.NoError(t, addTo(s, 2, 10))
	orderGame(t, s, 1, 2)
	b, err := json.Marshal(s.view(2, false))
	require.NoError(t, err)
	assert.NotContains(t, string(b), "secret")
	assert.Contains(t, string(b), `"mine":true`)

	// 저장했다 읽어도 그대로다
	raw, err := json.Marshal(s)
	require.NoError(t, err)
	var back roomState
	require.NoError(t, json.Unmarshal(raw, &back))
	assert.Equal(t, "민수", back.person("secret-friend").Name)
}

func TestRoomWords(t *testing.T) {
	assert.Len(t, roomMissions, 20)
	assert.Len(t, slices.Compact(slices.Sorted(slices.Values(roomMissions))), 20)
	assert.NotContains(t, roomPenalties, "면제!")
}

func startOrder(t *testing.T, s *roomState, players ...int) int {
	t.Helper()
	for _, id := range players {
		require.NoError(t, do(s, id, roomAct{Type: "order"}))
	}
	require.NoError(t, do(s, players[0], roomAct{Type: "start", Game: s.Game.ID}))
	return s.Game.ID
}

func TestGameEndsWithoutPlayers(t *testing.T) {
	s := newTestRoom(t, "민수", "지은")
	startOrder(t, s, 2, 3)
	require.NoError(t, do(s, 1, roomAct{Type: "kick", To: 2}))
	require.NotNil(t, s.Game)
	require.NoError(t, do(s, 1, roomAct{Type: "kick", To: 3}))
	assert.Nil(t, s.Game, "모두 내보내면 결과 없는 게임이 남지 않는다")

	s = newTestRoom(t, "민수")
	require.NoError(t, do(s, 2, roomAct{Type: "order"}))
	require.NoError(t, do(s, 2, roomAct{Type: "ready", Game: s.Game.ID}))
	assert.Nil(t, s.Game, "아무도 안 하면 접는다")
}

func TestReadyExtendsTheWait(t *testing.T) {
	s := newTestRoom(t, "민수")
	require.NoError(t, s.act(1, roomAct{Type: "order"}, nil, roomNow))
	require.NoError(t, s.act(2, roomAct{Type: "ready", Game: s.Game.ID, On: true}, nil, roomNow.Add(50*time.Second)))
	assert.False(t, s.due(roomNow.Add(100*time.Second)))
	assert.True(t, s.due(roomNow.Add(110*time.Second)))
}

func TestLateMissionPress(t *testing.T) {
	s := newTestRoom(t, "민수")
	require.NoError(t, do(s, 1, roomAct{Type: "mission", To: 2}))
	first := s.Game.ID
	require.NoError(t, do(s, 1, roomAct{Type: "mission", To: 2, Game: first}))
	second := s.Game.ID
	require.NotEqual(t, first, second)
	require.NoError(t, do(s, 2, roomAct{Type: "mission", To: 2, Game: first}))
	assert.Equal(t, second, s.Game.ID, "같이 누른 두 번째는 방금 뽑은 미션을 바꾸지 않는다")
	require.NoError(t, do(s, 1, roomAct{Type: "close", Game: second}))
	require.NoError(t, do(s, 2, roomAct{Type: "mission", To: 2, Game: second}))
	assert.Nil(t, s.Game)
}

func TestHostLeavesOldSeat(t *testing.T) {
	s := newTestRoom(t, "민수")
	_, err := s.join("k2", "", true)
	require.NoError(t, err)
	assert.Equal(t, []int{1}, s.inRoom())
}

func TestStrangerSeesNoNames(t *testing.T) {
	s := newTestRoom(t, "민수")
	require.NoError(t, addTo(s, 2, 10))
	s.Order = []int{2, 1}
	raw, err := json.Marshal(s.view(0, true))
	require.NoError(t, err)
	assert.Contains(t, string(raw), "곡10")
	assert.NotContains(t, string(raw), "민수")
	assert.NotContains(t, string(raw), "선우")
}

func TestHostComesBack(t *testing.T) {
	s := newTestRoom(t, "민수")
	for range 2 {
		id, err := s.join("host-phone", "", true)
		require.NoError(t, err)
		assert.Equal(t, roomHostID, id)
		assert.Equal(t, []int{1, 2}, s.inRoom(), "나갔다 와도 방 주인은 방에 있다")
	}
}
