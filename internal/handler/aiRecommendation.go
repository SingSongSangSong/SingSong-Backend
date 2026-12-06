package handler

// SongResponse songHomeResponse songResponse가 동일한 것으로 가정하고 사용
type SongResponse struct {
	SongNumber   int    `json:"songNumber"`
	SongName     string `json:"songName"`
	SingerName   string `json:"singerName"`
	SongInfoId   int64  `json:"songId"`
	Album        string `json:"album"`
	IsMr         bool   `json:"isMr"`
	IsLive       bool   `json:"isLive"`
	IsKeep       bool   `json:"isKeep"`
	KeepCount    int    `json:"keepCount"`
	CommentCount int    `json:"commentCount"`
	MelonLink    string `json:"melonLink"`
}

type UserProfileResponse struct {
	Songs []SongResponse `json:"songs"`
}
