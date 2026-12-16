package models

import (
	"encoding/json"
	"testing"
	"time"
)

func TestTokenResponseExpiry(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	cases := map[string]struct {
		body string
		want time.Time
		ok   bool
	}{
		"documented integer seconds": {`{"access_token":"x","expires_in":3600}`, now.Add(time.Hour), true},
		"numeric string":             {`{"access_token":"x","expires_in":"3600"}`, now.Add(time.Hour), true},
		"timestamp in expires_in":    {`{"access_token":"x","expires_in":"2026-12-15T13:00:00Z"}`, now.Add(time.Hour), true},
		"expires_at timestamp":       {`{"access_token":"x","expires_at":"2026-12-15T13:00:00Z"}`, now.Add(time.Hour), true},
		"no expiry":                  {`{"access_token":"x"}`, time.Time{}, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var resp TokenResponse
			if err := json.Unmarshal([]byte(tc.body), &resp); err != nil {
				t.Fatal(err)
			}
			got, ok := resp.Expiry(now)
			if ok != tc.ok || !got.Equal(tc.want) {
				t.Fatalf("Expiry() = %v, %v; want %v, %v", got, ok, tc.want, tc.ok)
			}
		})
	}
}
