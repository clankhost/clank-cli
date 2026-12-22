package output

import (
	"testing"
	"time"
)

func TestTimeSinceAndTimeUntil(t *testing.T) {
	now := time.Now().UTC()

	sinceCases := []struct {
		name string
		iso  string
		want string
	}{
		{"empty", "", "-"},
		{"invalid", "not-a-date", "not-a-date"},
		{"past seconds", now.Add(-20 * time.Second).Format(time.RFC3339), "just now"},
		{"past minutes", now.Add(-15 * time.Minute).Format(time.RFC3339), "15m ago"},
		{"past hours", now.Add(-3 * time.Hour).Format(time.RFC3339), "3h ago"},
		{"past days", now.Add(-48 * time.Hour).Format(time.RFC3339), "2d ago"},
		{"future minutes", now.Add(15*time.Minute + 10*time.Second).Format(time.RFC3339), "in 15m"},
		{"future hours", now.Add(2*time.Hour + 30*time.Second).Format(time.RFC3339), "in 2h"},
		{"future days", now.Add(7*24*time.Hour + time.Minute).Format(time.RFC3339), "in 7d"},
	}

	for _, tc := range sinceCases {
		t.Run("TimeSince/"+tc.name, func(t *testing.T) {
			if got := TimeSince(tc.iso); got != tc.want {
				t.Errorf("TimeSince(%s) = %q, want %q", tc.name, got, tc.want)
			}
		})
	}

	untilCases := []struct {
		name string
		iso  string
		want string
	}{
		{"empty", "", "-"},
		{"past expired", now.Add(-5 * time.Minute).Format(time.RFC3339), "expired"},
		{"future seconds", now.Add(30 * time.Second).Format(time.RFC3339), "in <1m"},
		{"future minutes", now.Add(15*time.Minute + 10*time.Second).Format(time.RFC3339), "in 15m"},
		{"future hours", now.Add(2*time.Hour + 30*time.Second).Format(time.RFC3339), "in 2h"},
		{"future days", now.Add(7*24*time.Hour + time.Minute).Format(time.RFC3339), "in 7d"},
	}

	for _, tc := range untilCases {
		t.Run("TimeUntil/"+tc.name, func(t *testing.T) {
			if got := TimeUntil(tc.iso); got != tc.want {
				t.Errorf("TimeUntil(%s) = %q, want %q", tc.name, got, tc.want)
			}
		})
	}
}
