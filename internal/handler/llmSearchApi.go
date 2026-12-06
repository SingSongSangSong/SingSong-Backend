package handler

import (
	"math/rand"
	"time"
)

type SearchResultForLLMResponse struct {
	SearchTexts []string `json:"searchTexts"`
}

// 랜덤으로 n개의 요소를 배열에서 선택
func getRandomElements(arr []string, n int) []string {
	// 시드 설정 (매번 다른 랜덤 값을 생성하기 위해)
	rand.Seed(time.Now().UnixNano())

	// 배열 길이가 n보다 작을 경우, 배열 자체를 반환
	if len(arr) < n {
		return arr
	}

	// n개의 랜덤 인덱스를 선택
	perm := rand.Perm(len(arr))[:n]

	// 선택된 인덱스를 바탕으로 배열에서 요소 추출
	var result []string
	for _, idx := range perm {
		result = append(result, arr[idx])
	}

	return result
}
