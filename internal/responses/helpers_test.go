package responses

import "encoding/json"

// jsonString encodes s as a JSON string literal for embedding in SSE test
// payloads.
func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
