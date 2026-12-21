package cmd

import (
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"llm-api-test/internal/registry"
	"llm-api-test/internal/runner"
)

// newSemanticsCmd builds the opt-in parameter-semantics observation command.
func newSemanticsCmd() *cobra.Command {
	var apiFormat string
	cmd := &cobra.Command{
		Use:   "semantics",
		Short: "Observe parameter semantics (reasoning effort, temperature, top_p)",
		Long: `Run the opt-in semantics-v1 observation suite: reasoning effort low vs
high on a pinned reasoning prompt, temperature 0 repeatability,
high-temperature diversity, and low top_p consistency. Facts are recorded for
observation only and do not form a pass/fail gate; the command exits 1 only
when a request fails.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			exitCode = runSemantics(cmd, apiFormat)
			return nil
		},
	}
	cmd.Flags().StringVar(&apiFormat, "api-format", "all", "API format to test: all, chat, responses, messages")
	return cmd
}

// runSemantics runs the parameter-semantics observation suite.
func runSemantics(cmd *cobra.Command, apiFormat string) int {
	out, errOut := cmd.OutOrStdout(), cmd.ErrOrStderr()
	if err := checkOutPath(); err != nil {
		fmt.Fprintln(errOut, err)
		return 2
	}
	cfg, err := loadConfig()
	if err != nil {
		fmt.Fprintf(errOut, "config: %v\n", err)
		return 2
	}
	formats, ok := resolveFormats(errOut, apiFormat)
	if !ok {
		return 2
	}
	for _, f := range formats {
		if f.Semantics == nil {
			fmt.Fprintf(errOut, "api format %q has no parameter semantics test\n", f.Name)
			return 2
		}
	}

	p := registry.Params{Config: cfg, Stream: false, Debug: debugWriter()}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	ctx = withGuard(ctx, cfg)

	var jsonReports []runner.SemanticsJSONReport
	code := 0
	first := true
	for _, f := range formats {
		sc := f.Semantics(p)
		for _, m := range cfg.Models {
			if !first {
				fmt.Fprintln(out)
			}
			first = false
			fmt.Fprintf(out, "base_url: %s  model: %s\n", cfg.BaseURL, m)
			fmt.Fprintf(out, "%s (%s)\n\n", f.Desc, runner.SemanticsSuite)
			rep := runner.RunSemantics(ctx, sc, m)
			jsonReports = append(jsonReports, rep.SemanticJSON(m, cfg.BaseURL, f.Name))
			fmt.Fprintln(out, runner.FormatSemanticsReport(rep))
			if rep.Failed > 0 {
				code = 1
			}
		}
	}
	if outPath != "" {
		if err := runner.WriteJSON(outPath, jsonReports); err != nil {
			fmt.Fprintf(errOut, "write --out %q: %v\n", outPath, err)
			return 2
		}
	}
	return code
}
