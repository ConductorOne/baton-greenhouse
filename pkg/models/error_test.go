package models

import (
	"encoding/json"
	"testing"
)

func TestAPIErrorMessageShapes(t *testing.T) {
	cases := map[string]struct {
		body string
		want string
	}{
		"v1 object":        {`{"message":"Validation error","errors":[{"message":"Email is taken","field":"email"}]}`, "Email is taken (field: email)"},
		"v3 string":        {`{"message":"Unprocessable Content","errors":["When passing a cursor, do not include other query params."]}`, "When passing a cursor, do not include other query params."},
		"v3 field map":     {`{"message":"Unprocessable Content","errors":[{"per_page":"600 number is greater than: 500"}]}`, "600 number is greater than: 500 (field: per_page)"},
		"v3 field map arr": {`{"message":"Unprocessable Content","errors":[{"primary_email":["has already been taken"]}]}`, `["has already been taken"] (field: primary_email)`},
		"empty errors":     {`{"message":"Not Found","errors":[]}`, "Not Found"},
		"message only":     {`{"message":"Resource not found"}`, "Resource not found"},
		"empty entry":      {`{"message":"Unprocessable Content","errors":[{}]}`, "Unprocessable Content"},
		"nothing":          {`{}`, "unknown error from Greenhouse API"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var e APIError
			if err := json.Unmarshal([]byte(tc.body), &e); err != nil {
				t.Fatalf("decode failed: %v", err)
			}
			if got := e.Message(); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}
