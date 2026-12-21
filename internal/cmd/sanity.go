package cmd

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/registry"
	"llm-api-test/internal/runner"
)

// newSanityCmd builds the deterministic quality-sanity test command.
func newSanityCmd() *cobra.Command {
	var apiFormat string
	cmd := &cobra.Command{
		Use:   "sanity",
		Short: "Run deterministic quality sanity questions",
		Long: `Run the sanity-v1 quality question set: 18 deterministic short
questions across arithmetic, logic, code, SQL, extraction, and instruction
following, run per API format and model as non-streamed requests with thinking
disabled. The set confirms basic output quality; it is not a benchmark.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			exitCode = runSanity(cmd, apiFormat)
			return nil
		},
	}
	cmd.Flags().StringVar(&apiFormat, "api-format", "all", "API format to test: all, chat, responses, messages")
	return cmd
}

// runSanity runs the quality-sanity set and returns the exit code.
func runSanity(cmd *cobra.Command, apiFormat string) int {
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
		if f.Sanity == nil {
			fmt.Fprintf(errOut, "api format %q has no quality sanity test\n", f.Name)
			return 2
		}
	}

	p := registry.Params{
		Config:          cfg,
		Stream:          false, // quality sanity is always non-streamed
		Debug:           debugWriter(),
		MaxOutputTokens: 2048,
		ReasoningEffort: "none",
	}
	questions := cases.SanityQuestions()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	ctx = withGuard(ctx, cfg)

	var jsonReports []runner.SanityJSONReport
	code := 0
	first := true
	for _, f := range formats {
		sc := f.Sanity(p)
		for _, m := range cfg.Models {
			if !first {
				fmt.Fprintln(out)
			}
			first = false
			fmt.Fprintf(out, "base_url: %s  model: %s\n", cfg.BaseURL, m)
			fmt.Fprintf(out, "%s Sanity (%s)\n\n", f.Desc, runner.SanitySuite)
			results := runner.RunSanity(ctx, sc, m, questions)
			for _, r := range results {
				fmt.Fprintf(out, "  %-28s %-12s %s\n", r.Question.ID, r.Question.Domain, r.Verdict)
				if r.Verdict != "PASS" && r.Detail != "" {
					fmt.Fprintf(out, "      %s\n", r.Detail)
				}
			}
			rep := runner.BuildSanityJSON(m, cfg.BaseURL, f.Name, results)
			jsonReports = append(jsonReports, rep)
			fmt.Fprintf(out, "\n  sanity: %d/%d PASS\n", rep.Passed, rep.Total)
			parts := make([]string, len(rep.Domains))
			for i, d := range rep.Domains {
				parts[i] = fmt.Sprintf("%s %d/%d", d.Domain, d.Passed, d.Total)
			}
			fmt.Fprintf(out, "  domains: %s\n", strings.Join(parts, "  "))
			if !rep.Support {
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
