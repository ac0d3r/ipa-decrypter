package ipatool

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"
)

// ParseLogObjects decodes the zerolog JSON lines of ipatool --format json
// output, skipping anything else.
func ParseLogObjects(output string) []map[string]any {
	var out []map[string]any
	for line := range strings.Lines(output) {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err == nil {
			out = append(out, m)
		}
	}
	return out
}

// LastSuccessLog returns the last log object with "success": true.
func LastSuccessLog(output string) (map[string]any, bool) {
	for _, obj := range slices.Backward(ParseLogObjects(output)) {
		if success, _ := obj["success"].(bool); success {
			return obj, true
		}
	}
	return nil, false
}

func StringSliceField(m map[string]any, key string) []string {
	items, _ := m[key].([]any)
	out := make([]string, 0, len(items))
	for _, item := range items {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func StringField(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

// FailureMessage extracts the most recent error from ipatool JSON logs.
func FailureMessage(output string) string {
	for _, obj := range slices.Backward(ParseLogObjects(output)) {
		if success, ok := obj["success"].(bool); ok && !success {
			if e := StringField(obj, "error"); e != "" {
				return e
			}
		}
		if StringField(obj, "level") == "error" {
			if e := cmp.Or(StringField(obj, "message"), StringField(obj, "error")); e != "" {
				return e
			}
		}
	}
	return ""
}
