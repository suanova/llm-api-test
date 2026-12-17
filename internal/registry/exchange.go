package registry

import (
	"encoding/json"
)

// AuthMode selects the credential sent with one request.
type AuthMode int

const (
	AuthDefault AuthMode = iota // the client's configured API key, protocol default header
	AuthMissing                 // omit the auth header entirely
	AuthInvalid                 // send a syntactically valid but wrong credential
)

// InvalidCredential is the wrong credential sent under AuthInvalid.
const InvalidCredential = "invalid-test-credential"

// TimingMS is the millisecond timing of one exchange. TTFB and TTFT are only
// measured for streamed responses.
type TimingMS struct {
	TTFBMS  int64 `json:"ttfb_ms,omitempty"`
	TTFTMS  int64 `json:"ttft_ms,omitempty"`
	TotalMS int64 `json:"total_ms"`
}

// TimingMSFrom converts request metrics into millisecond timing fields.
func TimingMSFrom(m Metrics) TimingMS {
	return TimingMS{
		TTFBMS:  m.TTFB.Milliseconds(),
		TTFTMS:  m.TTFT.Milliseconds(),
		TotalMS: m.Total.Milliseconds(),
	}
}

// Exchange is the machine-readable record of one HTTP request/response
// exchange made by a compatibility case.
type Exchange struct {
	Request     json.RawMessage   `json:"request,omitempty"`
	HTTPStatus  int               `json:"http_status"`
	Finish      string            `json:"finish,omitempty"`
	Terminal    string            `json:"terminal,omitempty"`
	Usage       json.RawMessage   `json:"usage,omitempty"`
	UsageIssues []string          `json:"usage_issues,omitempty"`
	Error       json.RawMessage   `json:"error,omitempty"`
	Err         string            `json:"err,omitempty"`
	Incomplete  bool              `json:"incomplete,omitempty"`
	TimingMS    TimingMS          `json:"timing_ms"`
	Raw         string            `json:"raw,omitempty"`
	Facts       map[string]string `json:"facts,omitempty"`
}
