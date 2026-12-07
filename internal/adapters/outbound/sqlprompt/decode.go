package sqlprompt

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/Quinos2003/querylens/internal/core/domain"
)

// Output is the decoded model answer.
type Output struct {
	SQL         string   `json:"sql"`
	Explanation string   `json:"explanation"`
	Tables      []string `json:"tables"`
}

// Decode extracts the first JSON object with a sql field from text. Models without strict
// structured output wrap JSON in code fences or prose, so both are tolerated.
func Decode(text string) (Output, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return Output{}, &domain.MalformedOutputError{Reason: "empty response"}
	}
	reason := "no JSON object with sql, explanation and tables found in: " + truncate(text, 200)
	for i := 0; i < len(text); i++ {
		if text[i] != '{' {
			continue
		}
		var out Output
		dec := json.NewDecoder(bytes.NewReader([]byte(text[i:])))
		if err := dec.Decode(&out); err != nil {
			continue
		}
		if strings.TrimSpace(out.SQL) == "" {
			if out.Explanation != "" {
				reason = "JSON object has an empty sql field: " + out.Explanation
			}
			continue
		}
		return out, nil
	}
	return Output{}, &domain.MalformedOutputError{Reason: reason}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
