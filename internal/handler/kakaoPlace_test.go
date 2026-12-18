package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func kakaoServer(t *testing.T, status int, body string, calls *int32, got **http.Request) *httptest.Server {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(calls, 1)
		if got != nil {
			*got = r
		}
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	t.Cleanup(s.Close)
	return s
}

func TestKakaoLookupPicksKaraoke(t *testing.T) {
	var calls int32
	var req *http.Request
	s := kakaoServer(t, 200, `{"documents":[
		{"category_name":"서비스,산업 > PC방","phone":"1","place_url":"http://p1"},
		{"category_name":"음식점 > 노래방","phone":"02-123","place_url":"http://p2"},
		{"category_name":"노래방","phone":"3","place_url":"http://p3"}]}`, &calls, &req)
	phone, url, err := KakaoPlaceLookup(s.URL, "k")(context.Background(), "코노", 37.5, 127.5)
	require.NoError(t, err)
	assert.Equal(t, "02-123", phone)
	assert.Equal(t, "http://p2", url)
	assert.Equal(t, "KakaoAK k", req.Header.Get("Authorization"))
	assert.Equal(t, "100", req.URL.Query().Get("radius"))
	assert.Equal(t, "127.5", req.URL.Query().Get("x"))
}

func TestKakaoLookupNoKaraoke(t *testing.T) {
	var calls int32
	s := kakaoServer(t, 200, `{"documents":[{"category_name":"PC방","phone":"1","place_url":"u"}]}`, &calls, nil)
	phone, url, err := KakaoPlaceLookup(s.URL, "k")(context.Background(), "x", 1, 2)
	require.NoError(t, err)
	assert.Empty(t, phone+url)
}

func TestKakaoLookupEmptyKeyNoCall(t *testing.T) {
	var calls int32
	s := kakaoServer(t, 200, `{}`, &calls, nil)
	phone, url, err := KakaoPlaceLookup(s.URL, "")(context.Background(), "x", 1, 2)
	require.NoError(t, err)
	assert.Empty(t, phone+url)
	assert.Zero(t, atomic.LoadInt32(&calls))
}

func TestKakaoLookupServerError(t *testing.T) {
	var calls int32
	s := kakaoServer(t, 500, `oops`, &calls, nil)
	_, _, err := KakaoPlaceLookup(s.URL, "k")(context.Background(), "x", 1, 2)
	assert.Error(t, err)
}
