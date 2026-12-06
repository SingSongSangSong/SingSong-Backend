package handler

import (
	"SingSong-Server/internal/pkg"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 앱은 1=쉬워요, 2=어려워요로 가정한다. 스키마가 이 두 줄을 넣고, 새로 넣는 선택지는 3부터 받는다.
func TestSchemaSeedsSongReviewOptions(t *testing.T) {
	db := pkg.NewTestPG(t)
	rows, err := db.Query(`select song_review_option_id, title, enum from song_review_option order by 1`)
	require.NoError(t, err)
	defer rows.Close()
	var got []string
	for rows.Next() {
		var id int64
		var title, enum string
		require.NoError(t, rows.Scan(&id, &title, &enum))
		got = append(got, title+"/"+enum)
		assert.Equal(t, int64(len(got)), id)
	}
	assert.Equal(t, []string{"쉬워요/EASY", "어려워요/HARD"}, got)

	var next int64
	require.NoError(t, db.QueryRow(`insert into song_review_option (title, enum) values ('x', 'X') returning song_review_option_id`).Scan(&next))
	assert.Equal(t, int64(3), next)
}
