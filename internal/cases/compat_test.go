package cases

import (
	"encoding/json"
	"strings"
	"testing"

	"llm-api-test/internal/registry"
)

func TestJudgeRejection(t *testing.T) {
	tests := []struct {
		name   string
		ex     registry.Exchange
		want   registry.CompatVerdict
		detail string
	}{
		{"400 error object", registry.Exchange{HTTPStatus: 400, Error: json.RawMessage(`{"type":"invalid_request_error"}`)}, registry.VerdictPass, "rejected as expected"},
		{"401 error string", registry.Exchange{HTTPStatus: 401, Error: json.RawMessage(`"unauthorized"`)}, registry.VerdictPass, "rejected as expected"},
		{"400 empty error object", registry.Exchange{HTTPStatus: 400, Error: json.RawMessage(`{}`)}, registry.VerdictFail, "without error object"},
		{"400 html body", registry.Exchange{HTTPStatus: 400, Raw: "<html>bad</html>"}, registry.VerdictFail, "without error object"},
		{"400 detail only", registry.Exchange{HTTPStatus: 400, Raw: `{"detail":"x"}`}, registry.VerdictFail, "without error object"},
		{"408 timeout", registry.Exchange{HTTPStatus: 408}, registry.VerdictInconclusive, "rejection not verified"},
		{"429 throttled", registry.Exchange{HTTPStatus: 429}, registry.VerdictInconclusive, "rejection not verified"},
		{"500 server error", registry.Exchange{HTTPStatus: 500, Error: json.RawMessage(`{"type":"server_error"}`)}, registry.VerdictFail, "expected rejection"},
		{"302 redirect", registry.Exchange{HTTPStatus: 302}, registry.VerdictFail, "expected rejection"},
		{"200 accepted", registry.Exchange{HTTPStatus: 200}, registry.VerdictFail, "expected rejection"},
		{"incomplete", registry.Exchange{HTTPStatus: 200, Incomplete: true, Err: "reset"}, registry.VerdictInconclusive, "did not complete"},
		{"no response", registry.Exchange{Err: "connection refused"}, registry.VerdictInconclusive, "did not complete"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res := JudgeRejection(tc.ex)
			if res.Verdict != tc.want {
				t.Errorf("Verdict = %q, want %q (detail %q)", res.Verdict, tc.want, res.Detail)
			}
			if !strings.Contains(res.Detail, tc.detail) {
				t.Errorf("Detail = %q, want to contain %q", res.Detail, tc.detail)
			}
			if len(res.Exchanges) != 1 {
				t.Errorf("Exchanges = %d, want 1", len(res.Exchanges))
			}
		})
	}
}

func TestValidErrorMember(t *testing.T) {
	tests := []struct {
		raw  string
		want bool
	}{
		{`{"a":1}`, true},
		{`"x"`, true},
		{`1`, true},
		{`true`, true},
		{`""`, false},
		{`null`, false},
		{`{}`, false},
		{`[]`, false},
		{`not json`, false},
		{``, false},
	}
	for _, tc := range tests {
		if got := ValidErrorMember(json.RawMessage(tc.raw)); got != tc.want {
			t.Errorf("ValidErrorMember(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}
}

func TestFailExIncompleteBecomesInconclusive(t *testing.T) {
	if res := FailEx(nil, "no exchange"); res.Verdict != registry.VerdictFail {
		t.Errorf("no exchange verdict = %q, want FAIL", res.Verdict)
	}
	if res := FailEx([]registry.Exchange{{HTTPStatus: 400}}, "http error"); res.Verdict != registry.VerdictFail {
		t.Errorf("http error verdict = %q, want FAIL", res.Verdict)
	}
	res := FailEx([]registry.Exchange{{HTTPStatus: 200, Incomplete: true, Raw: "raw"}}, "incomplete: %s", "reset")
	if res.Verdict != registry.VerdictInconclusive {
		t.Errorf("incomplete verdict = %q, want INCONCLUSIVE", res.Verdict)
	}
	if res.Raw != "raw" {
		t.Errorf("Raw = %q, want raw from last exchange", res.Raw)
	}
	if !strings.Contains(res.Detail, "incomplete: reset") {
		t.Errorf("Detail = %q, want formatted message", res.Detail)
	}
	pass := PassEx([]registry.Exchange{{HTTPStatus: 200, Raw: "ok-body"}}, "fine")
	if pass.Verdict != registry.VerdictPass || pass.Raw != "ok-body" || len(pass.Exchanges) != 1 {
		t.Errorf("PassEx = %+v, want PASS with Raw and Exchanges", pass)
	}
}

func TestCheckToolArgs(t *testing.T) {
	if err := CheckToolArgs([]byte(`{"location":"Shanghai"}`)); err != nil {
		t.Errorf("valid args error = %v", err)
	}
	if err := CheckToolArgs([]byte(`{"location":"Beijing"}`)); err == nil || !strings.Contains(err.Error(), "Beijing") {
		t.Errorf("wrong location error = %v, want mention of Beijing", err)
	}
	if err := CheckToolArgs([]byte(`not json`)); err == nil {
		t.Error("non-JSON args: want error")
	}
	if err := CheckToolArgs([]byte(`[]`)); err == nil {
		t.Error("array args: want error")
	}
}

func TestToolLocation(t *testing.T) {
	loc, err := ToolLocation([]byte(`{"location":"Beijing"}`))
	if err != nil || loc != "Beijing" {
		t.Errorf("ToolLocation = %q, %v; want Beijing, nil", loc, err)
	}
	for _, raw := range []string{`{"location":1}`, `{"other":"x"}`, `[]`, `not json`} {
		if _, err := ToolLocation([]byte(raw)); err == nil {
			t.Errorf("ToolLocation(%s) error = nil, want error", raw)
		}
	}
}

func TestMultiToolHelpers(t *testing.T) {
	for loc, want := range map[string]string{"Shanghai": MultiToolReceiptShanghai, "Beijing": MultiToolReceiptBeijing} {
		got, ok := MultiToolReceipt(loc)
		if !ok || got != want {
			t.Errorf("MultiToolReceipt(%q) = %q, %v; want %q, true", loc, got, ok, want)
		}
	}
	if _, ok := MultiToolReceipt("Shenzhen"); ok {
		t.Error("MultiToolReceipt(Shenzhen) ok = true, want false")
	}
	if !CheckMultiToolAnswer(MultiToolReceiptShanghai + " " + MultiToolReceiptBeijing) {
		t.Error("CheckMultiToolAnswer rejected both receipts")
	}
	if !CheckMultiToolAnswer(MultiToolReceiptBeijing + " " + MultiToolReceiptShanghai) {
		t.Error("CheckMultiToolAnswer rejected reversed receipts")
	}
	if CheckMultiToolAnswer(MultiToolReceiptShanghai) {
		t.Error("CheckMultiToolAnswer accepted one receipt")
	}
}

func TestCheckRecordToolArgs(t *testing.T) {
	for _, raw := range []string{
		`{"code":"probe","count":1,"ok":true}`,
		`{"code":"","count":0,"ok":false}`,
	} {
		if err := CheckRecordToolArgs([]byte(raw)); err != nil {
			t.Errorf("CheckRecordToolArgs(%s) error = %v", raw, err)
		}
	}
	for _, raw := range []string{
		`{"code":"probe","count":1}`,
		`{"code":"probe","count":1,"ok":true,"extra":1}`,
		`{"code":1,"count":1,"ok":true}`,
		`{"code":"probe","count":1.5,"ok":true}`,
		`{"code":"probe","count":"1","ok":true}`,
		`{"code":"probe","count":1,"ok":"true"}`,
		`not json`,
	} {
		if err := CheckRecordToolArgs([]byte(raw)); err == nil {
			t.Errorf("CheckRecordToolArgs(%s) error = nil, want error", raw)
		}
	}
}

func TestJSONEscapeOK(t *testing.T) {
	if !JSONEscapeOK(JSONEscapeExpected) {
		t.Error("JSONEscapeExpected rejected")
	}
	bad := []string{
		`{"quote":""hi"","backslash":"C:\\temp","newline":"line1\nline2","unicode":"你好"}`,
		`{"quote":"\"hi\"","backslash":"C:\temp","newline":"line1\nline2","unicode":"你好"}`,
		`{"quote":"\"hi\"","backslash":"C:\\temp","newline":"line1\\nline2","unicode":"你好"}`,
		`{"quote":"\"hi\"","backslash":"C:\\temp","newline":"line1\nline2","unicode":"caf\u00e9"}`,
		"not json",
	}
	for _, content := range bad {
		if JSONEscapeOK(content) {
			t.Errorf("JSONEscapeOK(%q) = true, want false", content)
		}
	}
}

func TestClassifyExchange(t *testing.T) {
	tests := []struct {
		name       string
		ex         registry.Exchange
		wantKind   string
		wantDetail string
		wantType   string
		wantCode   string
	}{
		{"accepted", registry.Exchange{HTTPStatus: 200}, OutcomeAccepted, "HTTP 200", "", ""},
		{
			"rejected with error object",
			registry.Exchange{HTTPStatus: 401, Error: json.RawMessage(`{"type":"authentication_error","code":"bad_key"}`)},
			OutcomeRejected, "HTTP 401, error present", "authentication_error", "bad_key",
		},
		{"rejected empty error object", registry.Exchange{HTTPStatus: 400, Error: json.RawMessage(`{}`)}, OutcomeUnexpected, "HTTP 400, without error object", "", ""},
		{"rejected html body", registry.Exchange{HTTPStatus: 400, Raw: "<html>bad</html>"}, OutcomeUnexpected, "HTTP 400, without error object", "", ""},
		{"408", registry.Exchange{HTTPStatus: 408}, OutcomeInconclusive, "HTTP 408; rejection not verified", "", ""},
		{"429", registry.Exchange{HTTPStatus: 429}, OutcomeInconclusive, "HTTP 429; rejection not verified", "", ""},
		{"500", registry.Exchange{HTTPStatus: 500, Error: json.RawMessage(`{"type":"server_error"}`)}, OutcomeUnexpected, "HTTP 500", "", ""},
		{"302", registry.Exchange{HTTPStatus: 302}, OutcomeUnexpected, "HTTP 302", "", ""},
		{"incomplete", registry.Exchange{HTTPStatus: 200, Incomplete: true, Err: "reset"}, OutcomeInconclusive, "did not complete: reset", "", ""},
		{"no response", registry.Exchange{Err: "refused"}, OutcomeInconclusive, "did not complete: refused", "", ""},
		{"malformed 200", registry.Exchange{HTTPStatus: 200, Err: "bad json"}, OutcomeUnexpected, "malformed 2xx: bad json", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			kind, detail, errType, errCode := ClassifyExchange(tc.ex)
			if kind != tc.wantKind {
				t.Errorf("kind = %q, want %q", kind, tc.wantKind)
			}
			if detail != tc.wantDetail {
				t.Errorf("detail = %q, want %q", detail, tc.wantDetail)
			}
			if errType != tc.wantType || errCode != tc.wantCode {
				t.Errorf("errType/errCode = %q/%q, want %q/%q", errType, errCode, tc.wantType, tc.wantCode)
			}
		})
	}
}
