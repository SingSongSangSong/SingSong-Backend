package handler

type LlmRequest struct {
	UserInput string `json:"userInput"`
	Lang      string `json:"lang"` // 앱에서 고른 언어. 옛 앱은 보내지 않는다
}
