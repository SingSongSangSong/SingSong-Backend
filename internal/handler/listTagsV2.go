package handler

import (
	"fmt"
	"github.com/pkg/errors"
)

type TagColumnMapping struct {
	Tag    string // 태그 이름 (한글)
	Column string // 데이터베이스 컬럼 이름
}

// 태그와 컬럼을 하나의 구조체로 관리
var tagColumnMappings = []TagColumnMapping{
	{Tag: "그시절띵곡", Column: "classics"},
	{Tag: "마무리송", Column: "finale"},
	{Tag: "고음송", Column: "high"},
	{Tag: "저음송", Column: "low"},
	{Tag: "댄스송", Column: "dance"},
	{Tag: "발라드송", Column: "ballads"},
	{Tag: "이별송", Column: "breakup"},
	{Tag: "R&B송", Column: "rnb"},
	{Tag: "듀엣송", Column: "duet"},
	{Tag: "썸송", Column: "ssum"},
	{Tag: "캐롤송", Column: "carol"},
	{Tag: "비올때송", Column: "rainy"},
	{Tag: "팝스타송", Column: "pop"},
	{Tag: "사회생활송", Column: "office"},
	{Tag: "축가송", Column: "wedding"},
	{Tag: "입대송", Column: "military"},
}

// 태그에서 컬럼으로 빠르게 접근할 수 있도록 맵을 생성
var tagToColumn = make(map[string]string)

func init() {
	// tagToColumn 맵을 초기화 (한 번만 실행)
	for _, mapping := range tagColumnMappings {
		tagToColumn[mapping.Tag] = mapping.Column
	}
}

// MapTagToColumn - 태그를 데이터베이스 컬럼으로 매핑
func MapTagToColumn(koreanTag string) (string, error) {
	if column, exists := tagToColumn[koreanTag]; exists {
		return column, nil
	}
	return "", errors.Wrap(fmt.Errorf("tag not found, tag cannot convert to english: %s", koreanTag), "최초 에러 발생 지점")
}
