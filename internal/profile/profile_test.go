package profile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSaveLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "deepseek-v4.1-flash.yaml")
	want := &Profile{
		Version:    Version,
		Model:      "deepseek-v4.1-flash",
		Source:     "baseline-snapshot",
		Generated:  "2026-12-17T08:00:00Z",
		Reviewed:   "2026-12-17",
		ReviewNote: "checked against vendor docs",
		Probes: map[string]ProbeObservation{
			"chat:probe-temperature-2": {Outcome: OutcomeAccepted, HTTPStatus: 200},
			"chat:probe-temperature-above": {
				Outcome:    OutcomeRejected,
				HTTPStatus: 400,
				ErrorType:  "invalid_request_error",
				ErrorCode:  "bad_range",
			},
			"chat:probe-logprobs-20": {
				Outcome:    OutcomeAccepted,
				HTTPStatus: 200,
				Facts:      map[string]string{"logprobs_present": "true"},
			},
		},
	}
	if err := Save(path, want); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.Version != want.Version || got.Model != want.Model || got.Source != want.Source ||
		got.Generated != want.Generated || got.Reviewed != want.Reviewed || got.ReviewNote != want.ReviewNote {
		t.Errorf("metadata mismatch: got %+v, want %+v", got, want)
	}
	if len(got.Probes) != len(want.Probes) {
		t.Fatalf("Probes = %d, want %d", len(got.Probes), len(want.Probes))
	}
	for id, wp := range want.Probes {
		gp, ok := got.Probes[id]
		if !ok {
			t.Fatalf("probe %s missing after round trip", id)
		}
		if gp.Outcome != wp.Outcome || gp.HTTPStatus != wp.HTTPStatus || gp.ErrorType != wp.ErrorType || gp.ErrorCode != wp.ErrorCode {
			t.Errorf("probe %s = %+v, want %+v", id, gp, wp)
		}
		if len(gp.Facts) != len(wp.Facts) {
			t.Errorf("probe %s facts = %v, want %v", id, gp.Facts, wp.Facts)
		}
		for k, v := range wp.Facts {
			if gp.Facts[k] != v {
				t.Errorf("probe %s fact %s = %q, want %q", id, k, gp.Facts[k], v)
			}
		}
	}
}

func TestLoadRejectsBadVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.yaml")
	data := "version: 2\nmodel: m\nprobes:\n  chat:probe-temperature-0:\n    outcome: accepted\n    http_status: 200\n"
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "version") {
		t.Errorf("Load error = %v, want version rejection", err)
	}
}

func TestLoadRejectsEmptyProbes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.yaml")
	data := "version: 1\nmodel: m\nprobes: {}\n"
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil || !strings.Contains(err.Error(), "probes") {
		t.Errorf("Load error = %v, want empty-probes rejection", err)
	}
}

func TestLoadMissingFile(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "nope.yaml")); err == nil {
		t.Error("Load missing file: want error")
	}
}

func TestIsReviewed(t *testing.T) {
	if (&Profile{}).IsReviewed() {
		t.Error("empty Reviewed: IsReviewed = true, want false")
	}
	if !(&Profile{Reviewed: "2026-12-17"}).IsReviewed() {
		t.Error("set Reviewed: IsReviewed = false, want true")
	}
}
