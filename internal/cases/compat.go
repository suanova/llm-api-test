package cases

import (
	"encoding/json"
	"fmt"
	"strings"

	"llm-api-test/internal/registry"
)

// Tool closure fixtures shared by the three format tool cases.
const (
	ToolClosurePrompt = `Call get_weather exactly once with location "Shanghai". After the tool result arrives, reply with exactly the receipt text.`
	ToolReceipt       = "RCPT_91"
)

// Multi-turn fixtures shared by the three format multi-turn cases.
const (
	MultiturnRememberPrompt = "Remember this code: ALPHA-7. Reply with exactly: OK"
	MultiturnAssistantReply = "OK"
	MultiturnRecallPrompt   = "Reply with exactly the code I asked you to remember."
	MultiturnAnswer         = "ALPHA-7"
)

// Truncation fixtures shared by the three format truncation cases.
const (
	TruncationPrompt    = "List every integer from 1 to 200, separated by single spaces, and do not stop early."
	TruncationMaxTokens = 32
)

// JSON escape fixtures for the chat and responses JSON-mode probes.
const (
	JSONEscapePrompt   = `Reply with only a JSON object with exactly four string fields: "quote" equal to the word hi wrapped in literal double quotes (the value is: double quote, h, i, double quote), "backslash" equal to C:\temp, "newline" equal to line1 followed by a newline character then line2, and "unicode" equal to 你好. Output valid JSON only.`
	JSONEscapeExpected = `{"quote":"\"hi\"","backslash":"C:\\temp","newline":"line1\nline2","unicode":"你好"}`
)

// Multi-tool closure fixtures shared by the three format multi-tool cases.
const (
	MultiToolPrompt          = `Call get_weather twice in the same turn: once for "Shanghai" and once for "Beijing". After both tool results arrive, reply with exactly the two receipt texts separated by a single space, in the order of the calls.`
	MultiToolReceiptShanghai = "RCPT_7A"
	MultiToolReceiptBeijing  = "RCPT_4B"
)

// ToolLocation extracts the string location argument from a tool call's raw
// JSON arguments.
func ToolLocation(raw []byte) (string, error) {
	var args map[string]any
	if err := json.Unmarshal(raw, &args); err != nil {
		return "", fmt.Errorf("tool arguments are not a JSON object: %w", err)
	}
	loc, ok := args["location"]
	if !ok {
		return "", fmt.Errorf("tool arguments missing location (got %v)", args)
	}
	s, ok := loc.(string)
	if !ok {
		return "", fmt.Errorf("tool arguments location = %v, want string", loc)
	}
	return s, nil
}

// MultiToolReceipt returns the distinct receipt for a multi-tool location.
func MultiToolReceipt(location string) (string, bool) {
	switch location {
	case "Shanghai":
		return MultiToolReceiptShanghai, true
	case "Beijing":
		return MultiToolReceiptBeijing, true
	}
	return "", false
}

// CheckMultiToolAnswer reports whether content carries both distinct receipts.
func CheckMultiToolAnswer(content string) bool {
	return strings.Contains(content, MultiToolReceiptShanghai) &&
		strings.Contains(content, MultiToolReceiptBeijing)
}

// CheckRecordToolArgs verifies strict record-tool arguments: exactly code
// (string), count (integer) and ok (boolean), with no extra keys.
func CheckRecordToolArgs(raw []byte) error {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return fmt.Errorf("tool arguments are not a JSON object: %w", err)
	}
	for k := range m {
		if k != "code" && k != "count" && k != "ok" {
			return fmt.Errorf("tool arguments have unexpected key %q", k)
		}
	}
	check := func(key string, target any) error {
		val, ok := m[key]
		if !ok {
			return fmt.Errorf("tool arguments missing %s", key)
		}
		if err := json.Unmarshal(val, target); err != nil {
			return fmt.Errorf("tool arguments %s has wrong type: %v", key, err)
		}
		return nil
	}
	var code string
	if err := check("code", &code); err != nil {
		return err
	}
	var count int
	if err := check("count", &count); err != nil {
		return err
	}
	var ok bool
	return check("ok", &ok)
}

type jsonEscapeFields struct {
	Quote     string `json:"quote"`
	Backslash string `json:"backslash"`
	Newline   string `json:"newline"`
	Unicode   string `json:"unicode"`
}

// JSONEscapeOK reports whether content is a JSON object whose string fields
// match the JSONEscapePrompt targets, including quotes, backslash, newline
// and non-ASCII characters.
func JSONEscapeOK(content string) bool {
	var got jsonEscapeFields
	if err := json.Unmarshal([]byte(strings.TrimSpace(content)), &got); err != nil {
		return false
	}
	return got.Quote == `"hi"` &&
		got.Backslash == `C:\temp` &&
		got.Newline == "line1\nline2" &&
		got.Unicode == "你好"
}

// PassEx returns a passing result carrying the given exchanges. Raw is copied
// from the last exchange so --verbose still shows the response body.
func PassEx(exchanges []registry.Exchange, detail string) *registry.CompatResult {
	res := &registry.CompatResult{Verdict: registry.VerdictPass, Detail: detail, Exchanges: exchanges}
	if n := len(exchanges); n > 0 {
		res.Raw = exchanges[n-1].Raw
	}
	return res
}

// FailEx returns a failing result carrying the given exchanges. When the last
// exchange is marked incomplete (no HTTP response or the stream broke before
// completion), the verdict is INCONCLUSIVE instead of FAIL.
func FailEx(exchanges []registry.Exchange, format string, args ...any) *registry.CompatResult {
	verdict := registry.VerdictFail
	if n := len(exchanges); n > 0 && exchanges[n-1].Incomplete {
		verdict = registry.VerdictInconclusive
	}
	res := &registry.CompatResult{Verdict: verdict, Detail: fmt.Sprintf(format, args...), Exchanges: exchanges}
	if n := len(exchanges); n > 0 {
		res.Raw = exchanges[n-1].Raw
	}
	return res
}

// Outcome kinds returned by ClassifyExchange.
const (
	OutcomeAccepted     = "accepted"
	OutcomeRejected     = "rejected"
	OutcomeInconclusive = "inconclusive"
	OutcomeUnexpected   = "unexpected"
)

// ClassifyExchange classifies one exchange. errType and errCode are extracted
// from the top-level error object when they are JSON string fields.
func ClassifyExchange(ex registry.Exchange) (kind, detail, errType, errCode string) {
	if ex.Incomplete || ex.HTTPStatus == 0 {
		detail = "did not complete"
		if ex.Err != "" {
			detail += ": " + ex.Err
		}
		return OutcomeInconclusive, detail, "", ""
	}
	if ex.HTTPStatus == 408 || ex.HTTPStatus == 429 {
		return OutcomeInconclusive, fmt.Sprintf("HTTP %d; rejection not verified", ex.HTTPStatus), "", ""
	}
	if ex.HTTPStatus >= 200 && ex.HTTPStatus < 300 {
		if ex.Err != "" {
			return OutcomeUnexpected, "malformed 2xx: " + ex.Err, "", ""
		}
		return OutcomeAccepted, fmt.Sprintf("HTTP %d", ex.HTTPStatus), "", ""
	}
	if ex.HTTPStatus >= 400 && ex.HTTPStatus < 500 {
		if ValidErrorMember(ex.Error) {
			errType, errCode = errorTypeCode(ex.Error)
			return OutcomeRejected, fmt.Sprintf("HTTP %d, error present", ex.HTTPStatus), errType, errCode
		}
		return OutcomeUnexpected, fmt.Sprintf("HTTP %d, without error object", ex.HTTPStatus), "", ""
	}
	return OutcomeUnexpected, fmt.Sprintf("HTTP %d", ex.HTTPStatus), "", ""
}

// errorTypeCode extracts string type/code fields from a provider error object.
func errorTypeCode(raw json.RawMessage) (errType, errCode string) {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return "", ""
	}
	if s, ok := m["type"].(string); ok {
		errType = s
	}
	if s, ok := m["code"].(string); ok {
		errCode = s
	}
	return errType, errCode
}

// JudgeRejection evaluates one exchange of a negative case: a 4xx response
// (except 408/429) carrying a valid top-level error member passes; anything
// else fails or is inconclusive.
func JudgeRejection(ex registry.Exchange) *registry.CompatResult {
	exchanges := []registry.Exchange{ex}
	result := func(verdict registry.CompatVerdict, detail string) *registry.CompatResult {
		return &registry.CompatResult{Verdict: verdict, Detail: detail, Raw: ex.Raw, Exchanges: exchanges}
	}
	kind, detail, _, _ := ClassifyExchange(ex)
	switch kind {
	case OutcomeInconclusive:
		return result(registry.VerdictInconclusive, detail)
	case OutcomeRejected:
		return result(registry.VerdictPass, fmt.Sprintf("rejected as expected (HTTP %d, error present)", ex.HTTPStatus))
	case OutcomeUnexpected:
		if ex.HTTPStatus >= 400 && ex.HTTPStatus < 500 {
			return result(registry.VerdictFail, fmt.Sprintf("rejected (HTTP %d) without error object", ex.HTTPStatus))
		}
		return result(registry.VerdictFail, fmt.Sprintf("expected rejection, got HTTP %d", ex.HTTPStatus))
	default: // accepted
		return result(registry.VerdictFail, fmt.Sprintf("expected rejection, got HTTP %d", ex.HTTPStatus))
	}
}

// ValidErrorMember reports whether raw is a non-null, non-empty JSON value
// (object with at least one key, non-empty string/array, or a scalar).
func ValidErrorMember(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return false
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return false
	}
	switch x := v.(type) {
	case nil:
		return false
	case string:
		return x != ""
	case map[string]any:
		return len(x) > 0
	case []any:
		return len(x) > 0
	default:
		return true
	}
}

// CheckToolArgs verifies that a tool call's raw JSON arguments are an object
// with location == "Shanghai".
func CheckToolArgs(raw []byte) error {
	var args map[string]any
	if err := json.Unmarshal(raw, &args); err != nil {
		return fmt.Errorf("tool arguments are not a JSON object: %w", err)
	}
	loc, ok := args["location"]
	if !ok {
		return fmt.Errorf("tool arguments missing location (got %v)", args)
	}
	if s, ok := loc.(string); !ok || s != "Shanghai" {
		return fmt.Errorf("tool arguments location = %v, want Shanghai", loc)
	}
	return nil
}
