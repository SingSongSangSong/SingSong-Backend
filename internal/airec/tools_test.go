package airec

import (
	"context"
	"database/sql"
	"fmt"
	"math/rand"
	"slices"
	"testing"

	"SingSong-Server/internal/pkg"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func gathered(t *testing.T, db *sql.DB, u User, p Plan) ([]string, string) {
	t.Helper()
	if p.Count == 0 {
		p.Count = 20
	}
	songs, mine, err := gather(context.Background(), Deps{DB: db, Rand: rand.New(rand.NewSource(1))}, u, p, nil)
	require.NoError(t, err)
	require.LessOrEqual(t, len(songs), maxPool)
	return titlesOf(Result{Songs: songs}), mine
}

func likesPool(t *testing.T, db *sql.DB, prefix string, n, likes int) {
	for i := range n {
		addSong(t, db, tsong{name: fmt.Sprintf("%s%d", prefix, i), artist: fmt.Sprintf("%s가수%d", prefix, i), genre: "발라드", gender: "남성", likes: likes})
	}
}

func TestGatherMineOnlyOwnSongs(t *testing.T) {
	db := pkg.NewTestPG(t)
	likesPool(t, db, "남", 30, 90000)
	mine := addSong(t, db, tsong{name: "내곡", artist: "가", genre: "발라드", gender: "남성", likes: 10}) // little-known songs stay
	noGender := addSong(t, db, tsong{name: "정보없는곡", artist: "나", genre: "발라드"})
	woman := addSong(t, db, tsong{name: "여자곡", artist: "다", genre: "발라드", gender: "여성"})
	removed := addSong(t, db, tsong{name: "뺀곡", artist: "라", genre: "발라드", gender: "남성"})
	others := addSong(t, db, tsong{name: "남의곡", artist: "마", genre: "발라드", gender: "남성"})
	oldList := addSong(t, db, tsong{name: "지운보관함곡", artist: "바", genre: "발라드", gender: "남성"})
	me := addMember(t, db, mine, noGender, woman, removed)
	addMember(t, db, others)
	mustExec(t, db, `update keep_song set deleted_at = now() where song_info_id = $1`, removed)
	mustExec(t, db, `with l as (insert into keep_list (member_id, keep_name, deleted_at) values ($1, '옛것', now()) returning keep_list_id)
		insert into keep_song (keep_list_id, song_info_id, song_number) select keep_list_id, $2, 1 from l`, me, oldList)

	got, how := gathered(t, db, User{MemberID: me}, Plan{Mine: "keep"})
	assert.ElementsMatch(t, []string{"내곡", "정보없는곡", "여자곡"}, got)
	assert.Equal(t, mineUsed, how)
	// a song known to miss the condition goes, one with no information stays
	got, _ = gathered(t, db, User{MemberID: me}, Plan{Mine: "keep", Cond: Query{Gender: "male"}})
	assert.ElementsMatch(t, []string{"내곡", "정보없는곡"}, got)
}

func TestGatherMineSung(t *testing.T) {
	db := pkg.NewTestPG(t)
	sung := addSong(t, db, tsong{name: "부른곡", artist: "가", gender: "남성"})
	clicked := addSong(t, db, tsong{name: "누른곡", artist: "나", gender: "남성"})
	me := addMember(t, db)
	mustExec(t, db, `insert into member_action (member_id, song_info_id, action_type, action_score) values ($1,$2,'SING',3),($1,$3,'CLICK',1)`, me, sung, clicked)
	got, how := gathered(t, db, User{MemberID: me}, Plan{Mine: "sung"})
	assert.Equal(t, []string{"부른곡"}, got)
	assert.Equal(t, mineUsed, how)
}

func TestGatherMineEmptyOrNoMatch(t *testing.T) {
	db := pkg.NewTestPG(t)
	likesPool(t, db, "남", 25, 90000)
	woman := addSong(t, db, tsong{name: "여자곡", artist: "다", genre: "발라드", gender: "여성", likes: 90000})
	got, how := gathered(t, db, User{MemberID: addMember(t, db)}, Plan{Mine: "keep", Cond: Query{Gender: "male"}})
	assert.Equal(t, mineEmpty, how)
	assert.Len(t, got, 25)
	got, how = gathered(t, db, User{MemberID: addMember(t, db, woman)}, Plan{Mine: "keep", Cond: Query{Gender: "male"}})
	assert.Equal(t, mineNoMatch, how)
	assert.Len(t, got, 25)
}

// Stated conditions are never relaxed, however few songs are left.
func TestGatherNeverRelaxes(t *testing.T) {
	db := pkg.NewTestPG(t)
	likesPool(t, db, "남", 30, 90000)
	addSong(t, db, tsong{name: "여자곡", artist: "다", genre: "발라드", gender: "여성", likes: 90000})
	addSong(t, db, tsong{name: "여자이별", artist: "라", genre: "발라드", gender: "여성", likes: 90000, tags: []string{"breakup"}})
	got, _ := gathered(t, db, User{}, Plan{Cond: Query{Gender: "female"}, ExcludeTags: []string{"breakup"}})
	assert.Equal(t, []string{"여자곡"}, got)
}

func TestGatherFame(t *testing.T) {
	db := pkg.NewTestPG(t)
	likesPool(t, db, "큰", 25, 60000)
	likesPool(t, db, "중", 5, 20000)
	likesPool(t, db, "작", 5, 3000)
	likesPool(t, db, "없", 5, 0)
	count := func(got []string, prefix string) (n int) {
		for _, s := range got {
			if string([]rune(s)[:1]) == prefix {
				n++
			}
		}
		return
	}
	got, _ := gathered(t, db, User{}, Plan{Fame: "everyone"})
	assert.Equal(t, 25, count(got, "큰"))
	assert.Len(t, got, 25)
	got, _ = gathered(t, db, User{}, Plan{Fame: "hidden"})
	assert.Equal(t, 5, count(got, "작"))
	assert.Len(t, got, 5)
	got, _ = gathered(t, db, User{}, Plan{}) // everything fits in 40, the known songs first
	assert.Len(t, got, 40)
	assert.Equal(t, 30, count(got[:30], "큰")+count(got[:30], "중"))
}

func TestGatherFameEveryoneFillsFromKnown(t *testing.T) {
	db := pkg.NewTestPG(t)
	likesPool(t, db, "큰", 3, 60000)
	likesPool(t, db, "중", 5, 20000)
	likesPool(t, db, "작", 5, 3000)
	got, _ := gathered(t, db, User{}, Plan{Fame: "everyone"})
	assert.Len(t, got, 8)
}

func TestGatherTitles(t *testing.T) {
	db := pkg.NewTestPG(t)
	addSong(t, db, tsong{name: "으르렁(Remix)", artist: "EXO", gender: "남성", likes: 8000})
	addSong(t, db, tsong{name: "으르렁", artist: "EXO", gender: "남성", likes: 8000})
	addSong(t, db, tsong{name: "Dynamite", artist: "Taio Cruz", gender: "남성", likes: 900000})
	addSong(t, db, tsong{name: "Dynamite", artist: "방탄소년단", gender: "남성", likes: 500000})
	addSong(t, db, tsong{name: "봄날", artist: "방탄소년단/BTS", gender: "남성", likes: 500000})
	addSong(t, db, tsong{name: "Gee", artist: "소녀시대", gender: "여성", likes: 500000})
	growl := addSong(t, db, tsong{name: "늑대와 미녀", artist: "EXO", gender: "남성", likes: 500})
	mustExec(t, db, `insert into song_foreign_name (song_info_id, name_en) values ($1, 'Wolf')`, growl)
	p := Plan{Cond: Query{Gender: "male"}, Fame: "everyone", Titles: []SongRef{{"으르렁", "엑소"}, {"다이너마이트", "BTS"}, {"DYNAMITE", "BTS"}, {"봄날", "방탄소년단"}, {"Gee", "소녀시대"}, {"Wolf", "EXO"}, {"없는 노래", "EXO"}}}
	got, _ := gathered(t, db, User{}, p)
	// titles the AI named keep their place whatever their likes, and still follow the conditions
	assert.ElementsMatch(t, []string{"으르렁", "Dynamite", "봄날", "늑대와 미녀"}, got[:4])
	assert.NotContains(t, got, "Gee")
	assert.NotContains(t, got, "으르렁(Remix)")
}

func TestGatherNewLeavesOutOwnSongs(t *testing.T) {
	db := pkg.NewTestPG(t)
	kept := addSong(t, db, tsong{name: "담은곡", artist: "가", likes: 90000})
	addSong(t, db, tsong{name: "새곡", artist: "나", likes: 90000})
	got, _ := gathered(t, db, User{MemberID: addMember(t, db, kept)}, Plan{New: true, Titles: []SongRef{{"담은곡", "가"}}})
	assert.Equal(t, []string{"새곡"}, got)
}

func TestGatherSpreadsNamedArtists(t *testing.T) {
	db := pkg.NewTestPG(t)
	var names []string
	for a := range 10 {
		names = append(names, fmt.Sprintf("팀%d", a))
		for i := range 10 {
			addSong(t, db, tsong{name: fmt.Sprintf("곡%d-%d", a, i), artist: names[a], likes: 100 + a*100000}) // likes must not crowd a team out
		}
	}
	songs, _, err := gather(context.Background(), Deps{DB: db}, User{}, Plan{Count: 10, Cond: Query{Artists: names}}, nil)
	require.NoError(t, err)
	per := map[string]int{}
	for _, s := range songs {
		per[s.Artist]++
	}
	assert.Len(t, per, 10)
	assert.Len(t, songs, 40)
}

func TestGatherSimilarToMine(t *testing.T) {
	db := pkg.NewTestPG(t)
	kept := addSong(t, db, tsong{name: "담은곡", artist: "가", likes: 90000})
	near := addSong(t, db, tsong{name: "가까운곡", artist: "나", likes: 90000})
	addEmb(t, db, kept, axisVec(1, 2, 0))
	addEmb(t, db, near, axisVec(1, 2, 0.1))
	got, how := gathered(t, db, User{MemberID: addMember(t, db, kept)}, Plan{Mine: "similar"})
	assert.Contains(t, got, "가까운곡")
	assert.NotContains(t, got, "담은곡")
	assert.Equal(t, mineSimilar, how)
}

// "붉은노을" alone starts with that song; "붉은노을 같은" leaves it out.
func TestGatherNamedSong(t *testing.T) {
	db := pkg.NewTestPG(t)
	red := addSong(t, db, tsong{name: "붉은노을", artist: "빅뱅", likes: 90000})
	near := addSong(t, db, tsong{name: "가까운곡", artist: "나", likes: 90000})
	addEmb(t, db, red, axisVec(1, 2, 0))
	addEmb(t, db, near, axisVec(1, 2, 0.1))
	for _, like := range []bool{false, true} {
		got, _ := gathered(t, db, User{}, Plan{Cond: Query{Songs: []SongRef{{"붉은노을", "빅뱅"}}}, Like: like})
		assert.Equal(t, !like, slices.Contains(got, "붉은노을"), "like=%v %v", like, got)
		assert.Contains(t, got, "가까운곡")
	}
}

func TestGatherExcludesArtistEverywhere(t *testing.T) {
	db := pkg.NewTestPG(t)
	addSong(t, db, tsong{name: "하루하루", artist: "빅뱅/BIGBANG", likes: 90000})
	addSong(t, db, tsong{name: "다른곡", artist: "나", likes: 90000})
	got, _ := gathered(t, db, User{}, Plan{Cond: Query{ExcludeArtists: []string{"빅뱅"}}, Titles: []SongRef{{"하루하루", "빅뱅"}}})
	assert.Equal(t, []string{"다른곡"}, got)
}

func TestGatherGuestGetsNoPopUnlessAsked(t *testing.T) {
	db := pkg.NewTestPG(t)
	addSong(t, db, tsong{name: "팝곡", artist: "A", country: "ENG", likes: 900000})
	addSong(t, db, tsong{name: "가요", artist: "B", country: "KOR", likes: 20000})
	got, _ := gathered(t, db, User{}, Plan{})
	assert.Equal(t, []string{"가요"}, got)
	got, _ = gathered(t, db, User{}, Plan{Cond: Query{Country: "ENG"}})
	assert.Equal(t, []string{"팝곡"}, got)
	got, _ = gathered(t, db, User{}, Plan{Titles: []SongRef{{"팝곡", "A"}}}) // the AI picked it for this request
	assert.Contains(t, got, "팝곡")
}

func TestGatherForeignReferenceSongAllowsPop(t *testing.T) {
	db := pkg.NewTestPG(t)
	seed := addSong(t, db, tsong{name: "Shape of You", artist: "Ed Sheeran", country: "ENG", likes: 90000})
	addEmb(t, db, seed, axisVec(1, 2, 0))
	for i := range 5 {
		addEmb(t, db, addSong(t, db, tsong{name: fmt.Sprintf("Pop%d", i), artist: fmt.Sprintf("P%d", i), country: "ENG", likes: 90000}), axisVec(1, 2, 0.1))
	}
	for _, like := range []bool{true, false} {
		got, _ := gathered(t, db, User{}, Plan{Like: like, Cond: Query{Songs: []SongRef{{"Shape of You", "Ed Sheeran"}}}})
		assert.Contains(t, got, "Pop0")
		assert.Equal(t, !like, slices.Contains(got, "Shape of You"))
	}
}

// The question wins over the member's usual singer gender.
func TestGatherSimilarToMineOtherGender(t *testing.T) {
	db := pkg.NewTestPG(t)
	kept := addSong(t, db, tsong{name: "담은곡", artist: "가", gender: "남성", likes: 90000})
	addEmb(t, db, kept, axisVec(1, 2, 0))
	for i := range 120 { // the nearest 100 are all men
		addEmb(t, db, addSong(t, db, tsong{name: fmt.Sprintf("남%d", i), artist: fmt.Sprintf("남%d", i), gender: "남성", likes: 90000}), axisVec(1, 2, 0.01))
	}
	for i := range 5 {
		addEmb(t, db, addSong(t, db, tsong{name: fmt.Sprintf("여%d", i), artist: fmt.Sprintf("여%d", i), gender: "여성", likes: 90000}), axisVec(1, 2, 0.2))
	}
	got, how := gathered(t, db, User{MemberID: addMember(t, db, kept), Gender: "MALE"}, Plan{Mine: "similar", Cond: Query{Gender: "female"}})
	assert.Equal(t, mineSimilar, how)
	assert.Len(t, got, 5)
}

func TestGatherPopFillsWholePool(t *testing.T) {
	db := pkg.NewTestPG(t)
	for i := range 60 {
		addSong(t, db, tsong{name: fmt.Sprintf("Pop%d", i), artist: fmt.Sprintf("P%d", i), country: "ENG", likes: 90000})
	}
	got, _ := gathered(t, db, User{}, Plan{Cond: Query{Country: "ENG"}})
	assert.Len(t, got, maxPool)
}

// A few singers own the biggest hits: the per-singer cap must not leave the answer short.
func TestGatherFameEveryoneCountsAfterCap(t *testing.T) {
	db := pkg.NewTestPG(t)
	for i := range 40 {
		addSong(t, db, tsong{name: fmt.Sprintf("큰%d", i), artist: fmt.Sprintf("스타%d", i%2), likes: 60000})
	}
	likesPool(t, db, "중", 30, 20000)
	got, _ := gathered(t, db, User{}, Plan{Fame: "everyone"})
	assert.GreaterOrEqual(t, len(got), 20)
}

func TestSameArtistNeedsAName(t *testing.T) {
	assert.False(t, sameArtist("빅뱅", "(드라마 OST)"))
	assert.False(t, sameArtist("(드라마 OST)", "(드라마 OST)"))
}

// Dynamite is filed with nine remixes that share its likes, so a draw nearly always picked a remix.
func TestGatherLeavesOutRemixes(t *testing.T) {
	db := pkg.NewTestPG(t)
	addSong(t, db, tsong{name: "Dynamite(Tropical Remix)", artist: "방탄소년단", likes: 450000})
	addSong(t, db, tsong{name: "Butter(Rocking Vibe Mix)", artist: "방탄소년단", likes: 290000})
	kept := addSong(t, db, tsong{name: "Bad Boy(PREP Remix)", artist: "레드벨벳", likes: 170000})
	addSong(t, db, tsong{name: "Dynamite", artist: "방탄소년단", likes: 450000})
	addSong(t, db, tsong{name: "사이렌 Remix", artist: "호미들", likes: 180000}) // the hit itself is a remix
	got, _ := gathered(t, db, User{}, Plan{})
	assert.ElementsMatch(t, []string{"Dynamite", "사이렌 Remix"}, got)
	got, _ = gathered(t, db, User{MemberID: addMember(t, db, kept)}, Plan{Mine: "keep"})
	assert.Equal(t, []string{"Bad Boy(PREP Remix)"}, got)
}

// Some genres are stored with a line break at the end ("댄스\n": IVE's I AM).
func TestGatherGenreWithLineBreak(t *testing.T) {
	db := pkg.NewTestPG(t)
	addSong(t, db, tsong{name: "I AM", artist: "IVE(아이브)", genre: "댄스\n", likes: 220000})
	got, _ := gathered(t, db, User{}, Plan{Cond: Query{Genres: []string{"댄스"}}})
	assert.Equal(t, []string{"I AM"}, got)
	v, err := LoadVocab(context.Background(), db)
	require.NoError(t, err)
	assert.Equal(t, []string{"댄스"}, v.Genres)
}

// "붉은노을" without its space must find the famous "붉은 노을", not the one filed without a space.
func TestGatherSeedIgnoresSpacing(t *testing.T) {
	db := pkg.NewTestPG(t)
	addSong(t, db, tsong{name: "붉은노을", artist: "MC Sniper", likes: 1286})
	red := addSong(t, db, tsong{name: "붉은 노을", artist: "빅뱅", likes: 132600})
	near := addSong(t, db, tsong{name: "가까운곡", artist: "나", likes: 90000})
	addEmb(t, db, red, axisVec(1, 2, 0))
	addEmb(t, db, near, axisVec(1, 2, 0.1))
	p := pool{}
	_, err := addSeedCandidates(context.Background(), db, p, Query{Songs: []SongRef{{"붉은노을", ""}}})
	require.NoError(t, err)
	require.Contains(t, p, near)
	assert.Equal(t, "붉은 노을", p[near].SeedTitle)
}

// "러시안 룰렛 (Russian Roulette)" has no English name on file; the bracket holds it.
func TestTitleSongsReadsBrackets(t *testing.T) {
	db := pkg.NewTestPG(t)
	id := addSong(t, db, tsong{name: "러시안 룰렛 (Russian Roulette)", artist: "레드벨벳"})
	got, err := titleSongs(context.Background(), db, Query{}, []SongRef{{"Russian Roulette", "레드벨벳"}})
	require.NoError(t, err)
	assert.Equal(t, []int64{id}, got)
}

// 손오공(Workout Remix) has a few more likes than 손오공 itself.
func TestTitleSongsPrefersTheOriginal(t *testing.T) {
	db := pkg.NewTestPG(t)
	remix := addSong(t, db, tsong{name: "손오공(Workout Remix)", artist: "세븐틴", likes: 187300})
	song := addSong(t, db, tsong{name: "손오공", artist: "세븐틴", likes: 187236})
	only := addSong(t, db, tsong{name: "음악의 신(뽕짝 Remix)", artist: "세븐틴", likes: 100})
	ids, err := titleSongs(context.Background(), db, Query{}, []SongRef{{"손오공", "세븐틴"}, {"손오공(Workout Remix)", "세븐틴"}, {"음악의 신", "세븐틴"}})
	require.NoError(t, err)
	assert.Equal(t, []int64{song, remix, only}, ids)
}
