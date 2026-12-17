package httpx

import "testing"

func TestJSONMember(t *testing.T) {
	body := []byte(`{"usage":{"a":1},"error":null}`)
	if got := string(JSONMember(body, "usage")); got != `{"a":1}` {
		t.Errorf("usage member = %s, want {\"a\":1}", got)
	}
	if got := string(JSONMember(body, "error")); got != "null" {
		t.Errorf("error member = %s, want null", got)
	}
	if got := JSONMember(body, "missing"); got != nil {
		t.Errorf("missing member = %s, want nil", got)
	}
	if got := JSONMember([]byte("<html>not json</html>"), "usage"); got != nil {
		t.Errorf("non-JSON member = %s, want nil", got)
	}
	if got := JSONMember([]byte(`[1,2]`), "usage"); got != nil {
		t.Errorf("array body member = %s, want nil", got)
	}
}

func TestJSONPathPresent(t *testing.T) {
	raw := []byte(`{"usage":{"prompt_tokens_details":{"cached_tokens":0},"cache_read_input_tokens":0}}`)
	if !JSONPathPresent(raw, "usage", "prompt_tokens_details", "cached_tokens") {
		t.Error("nested key with zero value must be present")
	}
	if !JSONPathPresent(raw, "usage", "cache_read_input_tokens") {
		t.Error("top-level key with zero value must be present")
	}
	if JSONPathPresent(raw, "usage", "prompt_cache_hit_tokens") {
		t.Error("absent key must not be present")
	}
	if JSONPathPresent(raw, "usage", "prompt_tokens_details", "missing") {
		t.Error("absent nested key must not be present")
	}
	if JSONPathPresent([]byte("not json"), "usage") {
		t.Error("non-JSON input must not be present")
	}
	nullLeaf := []byte(`{"usage":{"cache_read_input_tokens":null,"prompt_tokens":null}}`)
	if JSONPathPresent(nullLeaf, "usage", "cache_read_input_tokens") {
		t.Error("null leaf must count as missing, not observed")
	}
	if JSONPathPresent(nullLeaf, "usage", "prompt_tokens") {
		t.Error("null input leaf must count as missing, not observed")
	}
}
