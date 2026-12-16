// Package models contains data structures for the Greenhouse API.
package models

import (
	"bytes"
	"encoding/json"
	"sort"
)

// APIError represents an error response from the Greenhouse API.
type APIError struct {
	APIMessage string     `json:"message"`
	Errors     []APIIssue `json:"errors"`
}

// APIIssue is one entry of an error response's "errors" list. Harvest v1 sends
// {"message", "field"} objects; Harvest v3 sends plain strings or {field: message}
// objects. UnmarshalJSON accepts all three.
type APIIssue struct {
	Message string `json:"message"`
	Field   string `json:"field"`
}

// UnmarshalJSON decodes an error entry in any of the shapes Greenhouse sends. An
// unknown shape is kept as raw text so the rest of the error body still decodes.
func (i *APIIssue) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) > 0 && trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return err
		}
		*i = APIIssue{Message: s}
		return nil
	}
	if len(trimmed) == 0 || trimmed[0] != '{' {
		*i = APIIssue{Message: string(trimmed)}
		return nil
	}

	var obj map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &obj); err != nil {
		return err
	}

	if _, ok := obj["message"]; ok {
		type plain APIIssue
		var p plain
		if err := json.Unmarshal(trimmed, &p); err != nil {
			return err
		}
		*i = APIIssue(p)
		return nil
	}

	// {field: message}: take the alphabetically first field so the result is stable.
	if len(obj) == 0 {
		*i = APIIssue{}
		return nil
	}
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var msg string
	if json.Unmarshal(obj[keys[0]], &msg) != nil {
		msg = string(obj[keys[0]])
	}
	*i = APIIssue{Message: msg, Field: keys[0]}
	return nil
}

// Message implements the uhttp.ErrorResponse interface.
func (e *APIError) Message() string {
	if len(e.Errors) > 0 && e.Errors[0].Message != "" {
		msg := e.Errors[0].Message
		if e.Errors[0].Field != "" {
			msg += " (field: " + e.Errors[0].Field + ")"
		}
		return msg
	}
	if e.APIMessage != "" {
		return e.APIMessage
	}
	return "unknown error from Greenhouse API"
}
