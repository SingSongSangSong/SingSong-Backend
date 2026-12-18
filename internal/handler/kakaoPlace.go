package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// PlaceLookup fetches a place's phone and link live from Kakao. Results are never stored.
type PlaceLookup func(ctx context.Context, name string, lat, lng float64) (phone, placeURL string, err error)

func KakaoPlaceLookup(baseURL, restKey string) PlaceLookup {
	client := &http.Client{Timeout: 2 * time.Second}
	return func(ctx context.Context, name string, lat, lng float64) (string, string, error) {
		if restKey == "" {
			return "", "", nil
		}
		q := url.Values{"query": {name}, "x": {strconv.FormatFloat(lng, 'f', -1, 64)}, "y": {strconv.FormatFloat(lat, 'f', -1, 64)}, "radius": {"100"}, "size": {"5"}}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/v2/local/search/keyword.json?"+q.Encode(), nil)
		if err != nil {
			return "", "", err
		}
		req.Header.Set("Authorization", "KakaoAK "+restKey)
		resp, err := client.Do(req)
		if err != nil {
			return "", "", err
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return "", "", fmt.Errorf("kakao local: status %d", resp.StatusCode)
		}
		var body struct {
			Documents []struct {
				CategoryName string `json:"category_name"`
				Phone        string `json:"phone"`
				PlaceURL     string `json:"place_url"`
			} `json:"documents"`
		}
		if err = json.NewDecoder(resp.Body).Decode(&body); err != nil {
			return "", "", err
		}
		for _, d := range body.Documents {
			if strings.Contains(d.CategoryName, "노래방") {
				return d.Phone, d.PlaceURL, nil
			}
		}
		return "", "", nil
	}
}
