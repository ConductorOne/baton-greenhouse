package client

import (
	"encoding/json"
	"fmt"
	liburl "net/url"
	"strconv"
)

// RequestCompleted is a placeholder for the PermissionsToken when the query is completed.
const RequestCompleted = "request_completed_no_more_pages"

// queryValues encodes string, int and bool params; other types are skipped.
func queryValues(params map[string]interface{}) liburl.Values {
	p := liburl.Values{}
	for k, v := range params {
		switch value := v.(type) {
		case string:
			p.Add(k, value)
		case int:
			p.Add(k, strconv.Itoa(value))
		case bool:
			p.Add(k, strconv.FormatBool(value))
		}
	}
	return p
}

func urlAddQuery(url string, params map[string]interface{}) (string, error) {
	parsed, err := liburl.Parse(url)
	if err != nil {
		return "", fmt.Errorf("cannot parse URL, error: %w", err)
	}
	parsed.RawQuery = queryValues(params).Encode()
	return parsed.String(), nil
}

// JobPermissionPaginationTokens holds pagination tokens for job permission requests.
type JobPermissionPaginationTokens struct {
	JobPermissionsToken       string
	FutureJobPermissionsToken string
}

// SerializeTokens serializes pagination tokens to a JSON string.
func SerializeTokens(tokens JobPermissionPaginationTokens) (string, error) {
	b, err := json.Marshal(tokens)
	if err != nil {
		return "", fmt.Errorf("cannot serialize custom pagination tokens: %w", err)
	}

	return string(b), nil
}

// DeserializeTokens deserializes pagination tokens from a JSON string.
func DeserializeTokens(stringToken string) (JobPermissionPaginationTokens, error) {
	var tokens JobPermissionPaginationTokens
	if stringToken == "" {
		return tokens, nil
	}

	err := json.Unmarshal([]byte(stringToken), &tokens)
	if err != nil {
		return tokens, fmt.Errorf("cannot deserialize custom pagination tokens: %w", err)
	}

	return tokens, nil
}
