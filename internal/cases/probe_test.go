package cases

import (
	"encoding/json"
	"strings"
	"testing"

	"llm-api-test/internal/profile"
	"llm-api-test/internal/registry"
)

func TestJudgeProbeObservationOnly(t *testing.T) {
	accepted := JudgeProbe(nil, "chat:probe-temperature-0", registry.Exchange{HTTPStatus: 200})
	if accepted.Verdict != registry.VerdictInconclusive {
		t.Fatalf("Verdict = %q, want INCONCLUSIVE", accepted.Verdict)
	}
	if accepted.Detail != "observed accepted (HTTP 200)" {
		t.Errorf("Detail = %q, want observed accepted (HTTP 200)", accepted.Detail)
	}
	rejected := JudgeProbe(nil, "chat:probe-temperature-above", registry.Exchange{
		HTTPStatus: 400, Error: json.RawMessage(`{"type":"invalid_request_error"}`),
	})
	if rejected.Verdict != registry.VerdictInconclusive {
		t.Fatalf("Verdict = %q, want INCONCLUSIVE", rejected.Verdict)
	}
	if rejected.Detail != "observed rejected (HTTP 400, error present)" {
		t.Errorf("Detail = %q, want observed rejected (HTTP 400, error present)", rejected.Detail)
	}
	if len(rejected.Exchanges) != 1 {
		t.Errorf("Exchanges = %d, want 1", len(rejected.Exchanges))
	}
}

func profileWith(id string, obs profile.ProbeObservation) *profile.Profile {
	return &profile.Profile{Version: profile.Version, Probes: map[string]profile.ProbeObservation{id: obs}}
}

func TestJudgeProbeMissing(t *testing.T) {
	p := profileWith("chat:probe-top_p-0", profile.ProbeObservation{Outcome: profile.OutcomeAccepted, HTTPStatus: 200})
	res := JudgeProbe(p, "chat:probe-temperature-0", registry.Exchange{HTTPStatus: 200})
	if res.Verdict != registry.VerdictNotRun {
		t.Fatalf("Verdict = %q, want NOT_RUN", res.Verdict)
	}
	if res.Detail != "probe not in profile" {
		t.Errorf("Detail = %q, want probe not in profile", res.Detail)
	}
}

func TestJudgeProbeMatch(t *testing.T) {
	accepted := JudgeProbe(
		profileWith("chat:probe-temperature-2", profile.ProbeObservation{Outcome: profile.OutcomeAccepted, HTTPStatus: 200}),
		"chat:probe-temperature-2",
		registry.Exchange{HTTPStatus: 200},
	)
	if accepted.Verdict != registry.VerdictPass || !strings.Contains(accepted.Detail, "matches profile: accepted (HTTP 200)") {
		t.Errorf("accepted match = %+v, want PASS matches profile", accepted)
	}
	rejected := JudgeProbe(
		profileWith("chat:probe-temperature-above", profile.ProbeObservation{Outcome: profile.OutcomeRejected, HTTPStatus: 400}),
		"chat:probe-temperature-above",
		registry.Exchange{HTTPStatus: 400, Error: json.RawMessage(`{"type":"invalid_request_error"}`)},
	)
	if rejected.Verdict != registry.VerdictPass || !strings.Contains(rejected.Detail, "matches profile: rejected") {
		t.Errorf("rejected match = %+v, want PASS matches profile", rejected)
	}
}

func TestJudgeProbeMismatch(t *testing.T) {
	rejectedInProfile := JudgeProbe(
		profileWith("chat:probe-temperature-0", profile.ProbeObservation{Outcome: profile.OutcomeRejected, HTTPStatus: 400}),
		"chat:probe-temperature-0",
		registry.Exchange{HTTPStatus: 200},
	)
	if rejectedInProfile.Verdict != registry.VerdictFail || !strings.Contains(rejectedInProfile.Detail, "profile rejected, got accepted (HTTP 200)") {
		t.Errorf("mismatch = %+v, want FAIL profile rejected, got accepted", rejectedInProfile)
	}
	acceptedInProfile := JudgeProbe(
		profileWith("chat:probe-temperature-above", profile.ProbeObservation{Outcome: profile.OutcomeAccepted, HTTPStatus: 200}),
		"chat:probe-temperature-above",
		registry.Exchange{HTTPStatus: 400, Error: json.RawMessage(`{"type":"invalid_request_error"}`)},
	)
	if acceptedInProfile.Verdict != registry.VerdictFail || !strings.Contains(acceptedInProfile.Detail, "profile accepted, got rejected (HTTP 400, error present)") {
		t.Errorf("mismatch = %+v, want FAIL profile accepted, got rejected", acceptedInProfile)
	}
}

func TestJudgeProbeFacts(t *testing.T) {
	p := profileWith("chat:probe-logprobs-20", profile.ProbeObservation{
		Outcome: profile.OutcomeAccepted, HTTPStatus: 200,
		Facts: map[string]string{"logprobs_present": "true"},
	})
	ok := JudgeProbe(p, "chat:probe-logprobs-20", registry.Exchange{
		HTTPStatus: 200, Facts: map[string]string{"logprobs_present": "true"},
	})
	if ok.Verdict != registry.VerdictPass {
		t.Errorf("matching fact = %+v, want PASS", ok)
	}
	mismatch := JudgeProbe(p, "chat:probe-logprobs-20", registry.Exchange{
		HTTPStatus: 200, Facts: map[string]string{"logprobs_present": "false"},
	})
	if mismatch.Verdict != registry.VerdictFail || !strings.Contains(mismatch.Detail, "fact logprobs_present: profile true, got \"false\"") {
		t.Errorf("mismatched fact = %+v, want FAIL fact logprobs_present", mismatch)
	}
	missing := JudgeProbe(p, "chat:probe-logprobs-20", registry.Exchange{HTTPStatus: 200})
	if missing.Verdict != registry.VerdictFail || !strings.Contains(missing.Detail, "fact logprobs_present") {
		t.Errorf("missing fact = %+v, want FAIL fact logprobs_present", missing)
	}
}

func TestJudgeProbeUnexpected(t *testing.T) {
	res := JudgeProbe(
		profileWith("chat:probe-temperature-0", profile.ProbeObservation{Outcome: profile.OutcomeAccepted, HTTPStatus: 200}),
		"chat:probe-temperature-0",
		registry.Exchange{HTTPStatus: 500, Error: json.RawMessage(`{"type":"server_error"}`)},
	)
	if res.Verdict != registry.VerdictFail || !strings.Contains(res.Detail, "profile accepted, got HTTP 500") {
		t.Errorf("unexpected = %+v, want FAIL profile accepted, got HTTP 500", res)
	}
}

func TestJudgeProbeInconclusive(t *testing.T) {
	res := JudgeProbe(
		profileWith("chat:probe-temperature-0", profile.ProbeObservation{Outcome: profile.OutcomeAccepted, HTTPStatus: 200}),
		"chat:probe-temperature-0",
		registry.Exchange{HTTPStatus: 200, Incomplete: true, Err: "reset"},
	)
	if res.Verdict != registry.VerdictInconclusive || res.Detail != "did not complete: reset" {
		t.Errorf("inconclusive = %+v, want INCONCLUSIVE did not complete: reset", res)
	}
}
