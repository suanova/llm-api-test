// Package profile holds the baseline capability snapshot format used by the
// compatibility probe matrix. It is pure data: YAML load/save and validation.
package profile

import (
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// Version is the profile schema version supported by this tool.
const Version = 1

// Probe outcome values recorded in a profile.
const (
	OutcomeAccepted = "accepted"
	OutcomeRejected = "rejected"
)

// Profile is a reviewed, baseline-derived contract snapshot for one model.
type Profile struct {
	Version    int                         `yaml:"version"`
	Model      string                      `yaml:"model"`
	Source     string                      `yaml:"source"`
	Generated  string                      `yaml:"generated"`
	Reviewed   string                      `yaml:"reviewed,omitempty"`
	ReviewNote string                      `yaml:"review_note,omitempty"`
	Probes     map[string]ProbeObservation `yaml:"probes"`
}

// ProbeObservation is the baseline's observed result for one probe.
type ProbeObservation struct {
	Outcome    string            `yaml:"outcome"` // accepted | rejected
	HTTPStatus int               `yaml:"http_status"`
	ErrorType  string            `yaml:"error_type,omitempty"`
	ErrorCode  string            `yaml:"error_code,omitempty"`
	Facts      map[string]string `yaml:"facts,omitempty"`
}

// Load reads and validates a profile file.
func Load(path string) (*Profile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read profile %s: %w", path, err)
	}
	var p Profile
	if err := yaml.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("parse profile %s: %w", path, err)
	}
	if p.Version != Version {
		return nil, fmt.Errorf("profile %s: unsupported version %d (want %d)", path, p.Version, Version)
	}
	if len(p.Probes) == 0 {
		return nil, fmt.Errorf("profile %s: probes is empty", path)
	}
	return &p, nil
}

// Save writes a profile as YAML, creating parent directories as needed.
func Save(path string, p *Profile) error {
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create profile dir: %w", err)
		}
	}
	data, err := yaml.Marshal(p)
	if err != nil {
		return fmt.Errorf("marshal profile: %w", err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write profile %s: %w", path, err)
	}
	return nil
}

// IsReviewed reports whether the human review gate has been set.
func (p *Profile) IsReviewed() bool { return p.Reviewed != "" }
