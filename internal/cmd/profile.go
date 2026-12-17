package cmd

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/profile"
	"llm-api-test/internal/registry"
)

func newProfileCmd() *cobra.Command {
	var apiFormat string
	var force bool
	cmd := &cobra.Command{
		Use:   "profile",
		Short: "Generate a baseline profile snapshot from the probe matrix",
		Long: `Run the compatibility probe matrix against the configured baseline and
write a baseline profile YAML (reviewed gate empty until a human reviews it):

  llm-api-test profile -c baseline.yaml -o profiles/model.yaml`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			exitCode = runProfile(cmd, apiFormat, force)
			return nil
		},
	}
	cmd.Flags().StringVar(&apiFormat, "api-format", "all", "API format to probe: all, chat, responses, messages")
	cmd.Flags().BoolVar(&force, "force", false, "overwrite an existing profile file")
	return cmd
}

// runProfile runs a per-format basic preflight, then the probe matrix against
// the configured baseline, and writes the profile snapshot.
func runProfile(cmd *cobra.Command, apiFormat string, force bool) int {
	out, errOut := cmd.OutOrStdout(), cmd.ErrOrStderr()
	if outPath == "" {
		fmt.Fprintln(errOut, "profile: -o <path> is required")
		return 2
	}
	if !force {
		if _, err := os.Stat(outPath); err == nil {
			fmt.Fprintf(errOut, "profile %s already exists; use --force to overwrite\n", outPath)
			return 2
		}
	}
	cfg, err := loadConfig()
	if err != nil {
		fmt.Fprintf(errOut, "config: %v\n", err)
		return 2
	}
	if len(cfg.Models) != 1 {
		fmt.Fprintln(errOut, "profile is per model: configure exactly one model")
		return 2
	}
	fs, ok := resolveFormats(errOut, apiFormat)
	if !ok {
		return 2
	}
	model := cfg.Models[0]
	p := registry.Params{Config: cfg, Stream: false, Debug: debugWriter()}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	probes := map[string]profile.ProbeObservation{}
	var failures []string
	for _, f := range fs {
		var basic registry.CompatCase
		var fprobes []registry.CompatCase
		for _, cs := range f.Cases(p) {
			if cs.Name() == "basic" {
				basic = cs
			}
			if cs.Intent() == registry.IntentProbe {
				fprobes = append(fprobes, cs)
			}
		}
		if basic == nil {
			fmt.Fprintf(errOut, "preflight %s: no basic case\n", f.Name)
			return 1
		}
		res := basic.Run(ctx, model)
		if res.Verdict != registry.VerdictPass {
			fmt.Fprintf(errOut, "preflight %s: %s %s\n", f.Name, res.Verdict, res.Detail)
			return 1
		}
		for _, cs := range fprobes {
			res := cs.Run(ctx, model)
			if len(res.Exchanges) == 0 {
				failures = append(failures, fmt.Sprintf("%s: no exchange (%s)", cs.ID(), res.Detail))
				continue
			}
			ex := res.Exchanges[0]
			kind, detail, errType, errCode := cases.ClassifyExchange(ex)
			switch kind {
			case cases.OutcomeAccepted, cases.OutcomeRejected:
				obs := profile.ProbeObservation{
					Outcome:    kind,
					HTTPStatus: ex.HTTPStatus,
					ErrorType:  errType,
					ErrorCode:  errCode,
				}
				if len(ex.Facts) > 0 {
					obs.Facts = ex.Facts
				}
				probes[cs.ID()] = obs
			default:
				failures = append(failures, fmt.Sprintf("%s: %s (%s)", cs.ID(), kind, detail))
			}
		}
	}
	if len(failures) > 0 {
		for _, failure := range failures {
			fmt.Fprintln(errOut, "probe failed:", failure)
		}
		fmt.Fprintln(errOut, "profile not written")
		return 1
	}
	prof := &profile.Profile{
		Version:   profile.Version,
		Model:     model,
		Source:    "baseline-snapshot",
		Generated: time.Now().UTC().Format(time.RFC3339),
		Probes:    probes,
	}
	if err := profile.Save(outPath, prof); err != nil {
		fmt.Fprintf(errOut, "write profile: %v\n", err)
		return 1
	}
	accepted, rejected := 0, 0
	for _, obs := range probes {
		if obs.Outcome == profile.OutcomeAccepted {
			accepted++
		} else {
			rejected++
		}
	}
	fmt.Fprintf(out, "wrote %s: %d probes (%d accepted, %d rejected); review it and set reviewed: %s\n",
		outPath, len(probes), accepted, rejected, time.Now().UTC().Format("2006-01-02"))
	return 0
}
