package handler

import "testing"

func TestTJVideoIDIsBlocked(t *testing.T) {
	if got := TJVideoID("https://www.youtube.com/watch?v=eoiZiKi5Pfo"); got != "" {
		t.Fatalf("TJ video must stay hidden, got %q", got)
	}
}
