package handler

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSearchFold(t *testing.T) {
	for in, want := range map[string]string{
		"鄧紫棋": "邓紫棋", "小幸運": "小幸运", "告白氣球": "告白气球", "周杰伦": "周杰伦",
		"ROSÉ": "ROSE", "Beyoncé": "Beyonce", "Mỹ Tâm": "My Tam", "Hoàng Châu": "Hoang Chau", "Đ": "Đ",
		"が": "が", "パ": "パ", "봄날": "봄날", "spring day": "spring day", "": "",
	} {
		assert.Equal(t, want, searchFold(in), in)
	}
}
