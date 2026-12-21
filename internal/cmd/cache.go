package cmd

import (
	"context"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/registry"
	"llm-api-test/internal/runner"
)

var (
	cacheTurns              int
	cacheGroups             int
	cacheWait               time.Duration
	cacheMessagesTotalInput string
	cacheReasoningEffort    string
)

// newCacheCmd builds the cache hit-rate test command.
func newCacheCmd() *cobra.Command {
	var apiFormat, design string
	cmd := &cobra.Command{
		Use:   "cache",
		Short: "Run cache hit-rate tests (session or groups design)",
		RunE: func(cmd *cobra.Command, args []string) error {
			exitCode = runCache(cmd, apiFormat, design)
			return nil
		},
	}
	cmd.Flags().StringVar(&apiFormat, "api-format", "chat", "API format to test: all, chat, responses, messages")
	cmd.Flags().StringVar(&design, "design", "session", "cache design: session or groups")
	cmd.Flags().IntVar(&cacheTurns, "turns", 8, fmt.Sprintf("session turns (2-%d, session design)", len(cases.CacheQuestions)))
	cmd.Flags().IntVar(&cacheGroups, "groups", 8, "groups per format (1-50, groups design)")
	cmd.Flags().DurationVar(&cacheWait, "cache-wait", 3*time.Second, "wait after each prewarm probe (groups design)")
	cmd.Flags().StringVar(&cacheMessagesTotalInput, "messages-total-input", "unconfirmed", "messages total-input contract: unconfirmed, exclusive, or inclusive")
	cmd.Flags().StringVar(&cacheReasoningEffort, "reasoning-effort", "", "reasoning effort for reasoning-capable formats; none disables thinking (chat reasoning_effort, responses reasoning.effort, messages thinking disabled)")
	return cmd
}

// cacheContractFor resolves the total-input contract for one format.
func cacheContractFor(format, messagesSetting string) registry.TotalInputContract {
	if format != "messages" {
		return registry.ContractInclusive
	}
	return registry.TotalInputContract(messagesSetting)
}

// cacheTimeout returns the context budget for a cache command.
func cacheTimeout(design string, formats, models, turns, groups int, wait time.Duration) time.Duration {
	var t time.Duration
	if design == "groups" {
		requests := formats * models * groups * 4
		t = time.Duration(requests)*120*time.Second + time.Duration(formats*models*groups)*wait
	} else {
		t = time.Duration(formats*models*turns) * 120 * time.Second
	}
	if t < 10*time.Minute {
		t = 10 * time.Minute
	}
	return t
}

// runCache runs the selected cache design for the selected formats and models.
func runCache(cmd *cobra.Command, apiFormat, design string) int {
	out, errOut := cmd.OutOrStdout(), cmd.ErrOrStderr()

	if design != "session" && design != "groups" {
		fmt.Fprintf(errOut, "unknown --design %q (want session or groups)\n", design)
		return 2
	}
	if noStream {
		if design == "groups" {
			fmt.Fprintln(errOut, "--no-stream does not apply to cache --design groups: group probes are always streamed")
		} else {
			fmt.Fprintln(errOut, "--no-stream does not apply to cache: sessions are always non-streamed")
		}
		return 2
	}
	if design == "session" {
		if cmd.Flags().Changed("groups") {
			fmt.Fprintln(errOut, "--groups applies only to --design groups")
			return 2
		}
		if cmd.Flags().Changed("cache-wait") {
			fmt.Fprintln(errOut, "--cache-wait applies only to --design groups")
			return 2
		}
		if cacheTurns < 2 || cacheTurns > len(cases.CacheQuestions) {
			fmt.Fprintf(errOut, "turns must be between 2 and %d\n", len(cases.CacheQuestions))
			return 2
		}
	} else {
		if cmd.Flags().Changed("turns") {
			fmt.Fprintln(errOut, "--turns applies only to --design session")
			return 2
		}
		if cacheGroups < 1 || cacheGroups > 50 {
			fmt.Fprintln(errOut, "groups must be between 1 and 50")
			return 2
		}
		if cacheWait < 0 {
			fmt.Fprintln(errOut, "cache-wait must be >= 0")
			return 2
		}
	}
	switch cacheMessagesTotalInput {
	case "unconfirmed", "exclusive", "inclusive":
	default:
		fmt.Fprintf(errOut, "unknown --messages-total-input %q (want unconfirmed, exclusive, or inclusive)\n", cacheMessagesTotalInput)
		return 2
	}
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

	p := registry.Params{Config: cfg, Debug: debugWriter(), ReasoningEffort: cacheReasoningEffort} // Streaming mode is fixed per design.
	ctx, cancel := context.WithTimeout(context.Background(), cacheTimeout(design, len(formats), len(cfg.Models), cacheTurns, cacheGroups, cacheWait))
	defer cancel()
	ctx = withGuard(ctx, cfg)

	var jsonReports []any
	code := 0
	for _, f := range formats {
		if design == "groups" {
			cg := f.CacheGroups(p)
			if cg == nil {
				if apiFormat != "all" {
					fmt.Fprintf(errOut, "api format %q has no cache groups test\n", f.Name)
					return 2
				}
				continue
			}
			for mi, m := range cfg.Models {
				if mi > 0 {
					fmt.Fprintln(out)
				}
				fmt.Fprintf(out, "base_url: %s  model: %s\n", cfg.BaseURL, m)
				fmt.Fprintf(out, "design=groups  groups=%d  cache_wait=%s\n\n", cacheGroups, cacheWait)
				rep := runner.RunCacheGroups(ctx, cg, m, f.Name, cacheGroups, cacheWait, cacheContractFor(f.Name, cacheMessagesTotalInput), errOut)
				jsonReports = append(jsonReports, rep.CacheGroupsJSON(m, cfg.BaseURL, f.Name))
				fmt.Fprintln(out, runner.FormatCacheGroupsReport(rep))
				if rep.Failed > 0 || rep.AssertionPassed < rep.AssertionChecked {
					code = 1
				}
			}
			continue
		}
		cc := f.Cache(p)
		if cc == nil {
			if apiFormat != "all" {
				fmt.Fprintf(errOut, "api format %q has no cache test\n", f.Name)
				return 2
			}
			continue
		}
		for mi, m := range cfg.Models {
			if mi > 0 {
				fmt.Fprintln(out)
			}
			fmt.Fprintf(out, "base_url: %s  model: %s\n", cfg.BaseURL, m)
			fmt.Fprintf(out, "turns=%d\n\n", cacheTurns)
			rep := runner.RunCache(ctx, cc, m, cacheTurns, cacheContractFor(f.Name, cacheMessagesTotalInput), errOut)
			jsonReports = append(jsonReports, rep.CacheJSON(m, cfg.BaseURL, f.Name))
			fmt.Fprintln(out, runner.FormatCacheReport(rep))
			if rep.FailedTurns > 0 {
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
