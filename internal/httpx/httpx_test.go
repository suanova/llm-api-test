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
