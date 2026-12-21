package report

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
)

var sensitiveKeys = map[string]bool{
	"api_key":       true,
	"api-key":       true,
	"apikey":        true,
	"authorization": true,
	"x-api-key":     true,
	"x-api_key":     true,
	"secret":        true,
	"password":      true,
	"credential":    true,
	"credentials":   true,
	"access_token":  true,
	"refresh_token": true,
	"cookie":        true,
	"set-cookie":    true,
}

var (
	bearerPattern = regexp.MustCompile(`(?i)Bearer\s+[A-Za-z0-9._~+/=-]{5,}`)
	skPattern     = regexp.MustCompile(`sk-[A-Za-z0-9_-]{8,}`)
	urlUserInfo   = regexp.MustCompile(`(?i)(https?://)([^/@\s]+)@`)
	querySecret   = regexp.MustCompile(`(?i)([?&](?:api[_-]?key|key|token|access_token)=)[^&\s"']+`)
)

// SanitizeJSONBytes recursively redacts credential-like keys and known token
// patterns from a JSON document.
func SanitizeJSONBytes(data []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	var extra any
	if err := dec.Decode(&extra); err == nil {
		return nil, &json.SyntaxError{}
	}
	out, err := json.MarshalIndent(SanitizeValue(v), "", "  ")
	if err != nil {
		return nil, err
	}
	return append(out, '\n'), nil
}

// SanitizeValue recursively redacts a decoded JSON value.
func SanitizeValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			if sensitiveKeys[strings.ToLower(k)] {
				out[k] = "[REDACTED]"
				continue
			}
			out[k] = SanitizeValue(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = SanitizeValue(val)
		}
		return out
	case string:
		return sanitizeString(x)
	default:
		return v
	}
}

func sanitizeString(s string) string {
	s = bearerPattern.ReplaceAllString(s, "Bearer [REDACTED]")
	s = skPattern.ReplaceAllString(s, "[REDACTED]")
	s = urlUserInfo.ReplaceAllString(s, "${1}[REDACTED]@")
	s = querySecret.ReplaceAllString(s, "${1}[REDACTED]")
	return s
}

// ContainsSecret reports whether s still matches a credential-like pattern.
// Already-redacted placeholders are ignored so sanitized text is accepted.
func ContainsSecret(s string) bool {
	if strings.Contains(s, "[REDACTED]") {
		s = strings.ReplaceAll(s, "[REDACTED]", "")
	}
	return bearerPattern.MatchString(s) || skPattern.MatchString(s) ||
		urlUserInfo.MatchString(s) || querySecret.MatchString(s)
}
