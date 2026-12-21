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

var (
	gateTier                string
	gateDeclaredContext     int
	gateDeclaredTPM         int
	gateDeclaredRPM         int
	gateDeclaredConcurrency int
	gateJudgeP99            bool
	gateMessagesTotalInput  string
)

// gatePlanTier is the plan resolver; command tests replace it with compact
// durations so the CLI wiring runs in milliseconds.
var gatePlanTier = runner.PlanGateTier

func addGateFlags(cmd *cobra.Command) {
	cmd.Flags().StringVar(&gateTier, "tier", "all", "gate input-length tiers: all or comma-separated lt6k,6-16k,16-32k,32-64k,64-128k,128-256k")
	cmd.Flags().IntVar(&gateDeclaredContext, "declared-context", 0, "supplier-declared context window in tokens (0 = not declared)")
	cmd.Flags().IntVar(&gateDeclaredTPM, "declared-tpm", 0, "supplier-declared TPM limit (0 = not declared)")
	cmd.Flags().IntVar(&gateDeclaredRPM, "declared-rpm", 0, "supplier-declared RPM limit (0 = not declared)")
	cmd.Flags().IntVar(&gateDeclaredConcurrency, "declared-concurrency", 0, "supplier-declared concurrency limit (0 = not declared)")
	cmd.Flags().BoolVar(&gateJudgeP99, "p99", false, "judge TTFT P99 (runs each tier to >=300 valid samples)")
	cmd.Flags().StringVar(&gateMessagesTotalInput, "messages-total-input", "unconfirmed", "messages total-input contract: unconfirmed, exclusive, or inclusive")
}

// parseGateTiers resolves --tier to gate tiers in standard threshold-table
// order.
func parseGateTiers(spec string) ([]cases.GateTier, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" || spec == "all" {
		return cases.GateTiers(), nil
	}
	selected := map[string]bool{}
	for _, part := range strings.Split(spec, ",") {
		name := strings.ToLower(strings.TrimSpace(part))
		if name == "" {
			continue
		}
		if _, ok := cases.GateTierByName(name); !ok {
			return nil, fmt.Errorf("unknown --tier %q (want all or lt6k, 6-16k, 16-32k, 32-64k, 64-128k, 128-256k)", part)
		}
		selected[name] = true
	}
	if len(selected) == 0 {
		return nil, fmt.Errorf("--tier %q selects no tiers", spec)
	}
	out := make([]cases.GateTier, 0, len(selected))
	for _, tier := range cases.GateTiers() {
		if selected[tier.Name] {
			out = append(out, tier)
		}
	}
	return out, nil
}

// runGate executes `latency --scenario gate`: the TTFT gate scenario from
// the supplier onboarding standard appendix A.5.1/A.5.2.
func runGate(cmd *cobra.Command, o benchOpts) int {
	out, errOut := cmd.OutOrStdout(), cmd.ErrOrStderr()

	if noStream {
		fmt.Fprintln(errOut, "--no-stream does not apply to the TTFT gate scenario: it requires streaming TTFT")
		return 2
	}
	if o.InputTokens > 0 || o.PromptSalt {
		fmt.Fprintln(errOut, "--scenario gate cannot be combined with --input-tokens or --prompt-salt")
		return 2
	}
	if o.RPS > 0 || o.Duration > 0 {
		fmt.Fprintln(errOut, "--scenario gate cannot be combined with --rps/--duration")
		return 2
	}
	if o.FreshConnection {
		fmt.Fprintln(errOut, "--fresh-connection does not apply to --scenario gate")
		return 2
	}
	if o.ReasoningEffort != "" && o.ReasoningEffort != "none" {
		fmt.Fprintln(errOut, "--reasoning-effort must be none for --scenario gate (thinking is off by definition)")
		return 2
	}
	if cmd.Flags().Changed("max-output-tokens") && o.MaxOutputTokens != 1000 {
		fmt.Fprintln(errOut, "--max-output-tokens is fixed at 1000 for --scenario gate")
		return 2
	}
	if cmd.Flags().Changed("iterations") || cmd.Flags().Changed("concurrency") {
		fmt.Fprintln(errOut, "--iterations/--concurrency do not apply to --scenario gate (tier plans set the rate and in-flight cap)")
		return 2
	}
	if gateDeclaredContext < 0 || gateDeclaredTPM < 0 || gateDeclaredRPM < 0 || gateDeclaredConcurrency < 0 {
		fmt.Fprintln(errOut, "--declared-* flags must be >= 0")
		return 2
	}
	switch gateMessagesTotalInput {
	case "unconfirmed", "exclusive", "inclusive":
	default:
		fmt.Fprintf(errOut, "unknown --messages-total-input %q (want unconfirmed, exclusive, or inclusive)\n", gateMessagesTotalInput)
		return 2
	}
	selected, err := parseGateTiers(gateTier)
	if err != nil {
		fmt.Fprintf(errOut, "%v\n", err)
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
	formats, ok := resolveFormats(errOut, o.APIFormat)
	if !ok {
		return 2
	}
	for _, f := range formats {
		if f.Gate == nil {
			fmt.Fprintf(errOut, "api format %q has no TTFT gate scenario\n", f.Name)
			return 2
		}
	}

	limits := runner.GateLimits{
		ContextTokens: gateDeclaredContext,
		TPM:           gateDeclaredTPM,
		RPM:           gateDeclaredRPM,
		Concurrency:   gateDeclaredConcurrency,
		JudgeP99:      gateJudgeP99,
	}
	plans := make([]runner.GateTierPlan, len(selected))
	for i, tier := range selected {
		plans[i] = gatePlanTier(tier, limits)
	}

	// Worst-case budget: every applicable tier runs to its cap, plus one
	// request timeout for draining.
	var budget time.Duration
	for _, p := range plans {
		if p.Applicable {
			budget += p.Warmup + p.SteadyCap + p.RequestTimeout
		}
	}
	budget *= time.Duration(len(formats) * len(cfg.Models))
	if budget < 10*time.Minute {
		budget = 10 * time.Minute
	}
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()
	ctx = withGuard(ctx, cfg)

	p := registry.Params{
		Config:          cfg,
		Stream:          true,
		Debug:           debugWriter(),
		MaxOutputTokens: 1000,
		ReasoningEffort: "none",
	}
	var jsonReports []runner.GateJSONReport
	code := 0
	first := true
	for _, f := range formats {
		gc := f.Gate(p)
		contract := cacheContractFor(f.Name, gateMessagesTotalInput)
		for _, m := range cfg.Models {
			if !first {
				fmt.Fprintln(out)
			}
			first = false
			fmt.Fprintf(out, "base_url: %s  model: %s  api_format: %s\n", cfg.BaseURL, m, f.Name)
			for _, plan := range plans {
				rep := runner.RunGateTier(ctx, gc, m, plan, contract, errOut)
				jsonReports = append(jsonReports, rep.GateJSON(m, cfg.BaseURL, f.Name))
				fmt.Fprintln(out, runner.FormatGateReport(rep))
				if rep.Status == runner.GateFail || rep.Status == runner.GateInconclusive {
					code = 1
				}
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
