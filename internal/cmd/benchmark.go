package cmd

import (
	"context"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/spf13/cobra"

	"llm-api-test/internal/cases"
	"llm-api-test/internal/registry"
	"llm-api-test/internal/runner"
)

// benchOpts carries the shared benchmark-command flags into the runner. Each
// command owns its own instance so per-command defaults cannot clobber each
// other (pflag writes through the bound pointer).
type benchOpts struct {
	Mode            string
	Scenario        string
	APIFormat       string
	Iterations      int
	Concurrency     int
	InputTokens     int
	PromptSalt      bool
	MaxOutputTokens int
	ReasoningEffort string
	FreshConnection bool
	RPS             float64 // rate mode: offered requests/second; 0 = wave mode
	Duration        time.Duration
	MaxInFlight     int
}

// newLatencyCmd builds the latency benchmark command (short pong prompt).
func newLatencyCmd() *cobra.Command {
	o := benchOpts{Mode: "latency", Iterations: 10, Concurrency: 5, MaxOutputTokens: 4096, MaxInFlight: 1024}
	cmd := &cobra.Command{
		Use:   "latency",
		Short: "Run latency benchmarks (short pong prompt)",
		RunE: func(cmd *cobra.Command, args []string) error {
			exitCode = runBenchmark(cmd, o)
			return nil
		},
	}
	cmd.Flags().StringVar(&o.Scenario, "scenario", "", "run the scenario suite: short, long-input, long-output, all, or gate (TTFT gate scenario)")
	addBenchmarkFlags(cmd, &o)
	addGateFlags(cmd)
	return cmd
}

// newThroughputCmd builds the throughput benchmark command (long prompt).
func newThroughputCmd() *cobra.Command {
	o := benchOpts{Mode: "throughput", Iterations: 3, Concurrency: 3, MaxOutputTokens: 4096, MaxInFlight: 1024}
	cmd := &cobra.Command{
		Use:   "throughput",
		Short: "Run throughput benchmarks (long prompt)",
		RunE: func(cmd *cobra.Command, args []string) error {
			exitCode = runBenchmark(cmd, o)
			return nil
		},
	}
	cmd.Flags().StringVar(&o.Scenario, "scenario", "", "run a scenario suite: short, long-input, long-output, reasoning, or all")
	addBenchmarkFlags(cmd, &o)
	return cmd
}

// addBenchmarkFlags registers the flags shared by the benchmark commands.
// Throughput defaults to 3x3 because each request is expensive (long prompt);
// latency defaults to 5x10.
func addBenchmarkFlags(cmd *cobra.Command, o *benchOpts) {
	cmd.Flags().StringVar(&o.APIFormat, "api-format", "chat", "API format to test: all, chat, responses, messages")
	cmd.Flags().IntVar(&o.Concurrency, "concurrency", o.Concurrency, "concurrent requests per iteration")
	cmd.Flags().IntVar(&o.Iterations, "iterations", o.Iterations, "iterations per benchmark case")
	cmd.Flags().IntVar(&o.InputTokens, "input-tokens", o.InputTokens, "replace the prompt with a generated filler prompt of about N tokens (0 = built-in prompt)")
	cmd.Flags().BoolVar(&o.PromptSalt, "prompt-salt", false, "prepend a random nonce to each --input-tokens filler prompt so no two requests share a prefix (uncached traffic)")
	cmd.Flags().IntVar(&o.MaxOutputTokens, "max-output-tokens", o.MaxOutputTokens, "generation cap per request, in tokens")
	cmd.Flags().StringVar(&o.ReasoningEffort, "reasoning-effort", o.ReasoningEffort, "reasoning effort for reasoning-capable formats; none disables thinking (chat reasoning_effort, responses reasoning.effort, messages thinking disabled)")
	cmd.Flags().BoolVar(&o.FreshConnection, "fresh-connection", false, "open a new connection per request (disable keep-alive reuse)")
	cmd.Flags().Float64Var(&o.RPS, "rps", o.RPS, "rate mode: offer this many requests per second (needs --duration)")
	cmd.Flags().DurationVar(&o.Duration, "duration", o.Duration, "rate mode: how long to offer the rate (e.g. 3m)")
	cmd.Flags().IntVar(&o.MaxInFlight, "max-in-flight", o.MaxInFlight, "rate mode: in-flight cap; over-cap ticks are counted as shed")
}

// runBenchmark runs the benchmark for the given mode and returns the exit code.
func runBenchmark(cmd *cobra.Command, o benchOpts) int {
	out, errOut := cmd.OutOrStdout(), cmd.ErrOrStderr()
	if o.Scenario == "gate" {
		return runGate(cmd, o)
	}

	if o.RPS > 0 && o.Duration <= 0 {
		fmt.Fprintln(errOut, "--rps requires --duration (e.g. --duration 3m)")
		return 2
	}
	if o.RPS <= 0 && o.Duration > 0 {
		fmt.Fprintln(errOut, "--duration requires --rps")
		return 2
	}
	if o.RPS > 0 && o.MaxInFlight <= 0 {
		fmt.Fprintln(errOut, "--max-in-flight must be > 0 in rate mode")
		return 2
	}
	if o.PromptSalt && o.InputTokens <= 0 {
		fmt.Fprintln(errOut, "--prompt-salt requires --input-tokens")
		return 2
	}
	if err := checkOutPath(); err != nil {
		fmt.Fprintln(errOut, err)
		return 2
	}

	var scenarios []cases.Scenario
	if o.Scenario != "" {
		if o.InputTokens > 0 || o.PromptSalt {
			fmt.Fprintln(errOut, "--scenario cannot be combined with --input-tokens or --prompt-salt")
			return 2
		}
		if o.RPS > 0 || o.Duration > 0 {
			fmt.Fprintln(errOut, "--scenario cannot be combined with --rps/--duration")
			return 2
		}
		if o.Scenario == "all" {
			scenarios = cases.Scenarios()
		} else {
			sc, ok := cases.ScenarioByName(o.Scenario)
			if !ok {
				fmt.Fprintf(errOut, "unknown --scenario %q (want short, long-input, long-output, reasoning, or all)\n", o.Scenario)
				return 2
			}
			scenarios = []cases.Scenario{sc}
		}
		if !cmd.Flags().Changed("iterations") {
			o.Iterations = 20
			if o.Mode == "throughput" {
				o.Iterations = 3 // reasoning/throughput scenarios are expensive
			}
		}
		if !cmd.Flags().Changed("concurrency") {
			o.Concurrency = 1
		}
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
	prompt, promptLabel := cases.PongPrompt, "pong"
	if o.Mode == "throughput" {
		prompt, promptLabel = cases.LongPrompt, "long"
	}
	promptOf := func() registry.BenchmarkPrompt { return registry.BenchmarkPrompt{Text: prompt} }
	if o.InputTokens > 0 {
		promptLabel = fmt.Sprintf("filler:%d", o.InputTokens)
		if o.PromptSalt {
			// A fresh nonce per request defeats the provider's prefix cache.
			promptLabel = fmt.Sprintf("filler+salt:%d", o.InputTokens)
			promptOf = func() registry.BenchmarkPrompt {
				return registry.BenchmarkPrompt{Text: cases.FillerPromptSalt(o.InputTokens)}
			}
		} else {
			prompt = cases.FillerPrompt(o.InputTokens)
		}
	}

	p := registry.Params{
		Config:          cfg,
		Stream:          !noStream,
		Debug:           debugWriter(),
		MaxOutputTokens: o.MaxOutputTokens,
		ReasoningEffort: o.ReasoningEffort,
		FreshConnection: o.FreshConnection,
	}
	timeout := benchmarkCommandTimeout(len(formats), len(cfg.Models), len(scenarios), o.Iterations, o.Concurrency)
	if o.RPS > 0 {
		timeout = o.Duration + rateDrainTimeout
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	ctx = withGuard(ctx, cfg)

	freshSuffix := ""
	if o.FreshConnection {
		freshSuffix = "  fresh_connection=true"
	}

	type benchmarkRun struct {
		scenario *cases.Scenario
		promptOf func() registry.BenchmarkPrompt
		label    string
	}
	var jsonReports []runner.BenchmarkJSONReport
	code := 0
	first := true
	for _, f := range formats {
		bc := f.Benchmark(p)
		for _, m := range cfg.Models {
			var runs []benchmarkRun
			if len(scenarios) == 0 {
				runs = []benchmarkRun{{promptOf: promptOf, label: promptLabel}}
			} else {
				for i := range scenarios {
					sc := scenarios[i]
					runs = append(runs, benchmarkRun{
						scenario: &sc,
						promptOf: scenarioPromptSource(sc),
						label:    sc.Name,
					})
				}
			}
			for _, rr := range runs {
				if !first {
					fmt.Fprintln(out)
				}
				first = false
				fmt.Fprintf(out, "base_url: %s  model: %s\n", cfg.BaseURL, m)
				if o.RPS > 0 {
					fmt.Fprintf(out, "rps=%.1f  duration=%s  prompt=%s%s\n\n", o.RPS, o.Duration, rr.label, freshSuffix)
				} else if rr.scenario != nil {
					fmt.Fprintf(out, "scenario=%s  iterations=%d  concurrency=%d%s\n\n",
						rr.scenario.Name, o.Iterations, o.Concurrency, freshSuffix)
				} else {
					fmt.Fprintf(out, "iterations=%d  concurrency=%d  prompt=%s%s\n\n",
						o.Iterations, o.Concurrency, rr.label, freshSuffix)
				}

				var rep runner.BenchmarkReport
				if o.RPS > 0 {
					rep = runner.RunRate(ctx, bc, m, rr.promptOf, o.RPS, o.Duration, o.MaxInFlight, errOut)
				} else {
					rep = runner.RunBenchmark(ctx, bc, m, rr.promptOf, o.Iterations, o.Concurrency, errOut)
				}
				rep.Stream = p.Stream
				rep.Mode = o.Mode
				// The report stores the label: a filler prompt is far too large
				// to embed, and the built-in prompts are identified by their label.
				rep.Prompt = rr.label
				if rr.scenario != nil {
					rep.Scenario = rr.scenario.Name
				}
				rep.FreshConnection = o.FreshConnection
				jsonReports = append(jsonReports, rep.JSON(m, cfg.BaseURL, f.Name))
				fmt.Fprintln(out, runner.FormatBenchmarkReport(rep))
				if rep.Failed > 0 || rep.AssertionChecked > rep.AssertionPassed {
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

// scenarioPromptSource returns a per-request prompt source for one scenario
// run: request k gets sample index k, with a check bound to the same index.
func scenarioPromptSource(sc cases.Scenario) func() registry.BenchmarkPrompt {
	var n atomic.Int64
	return func() registry.BenchmarkPrompt {
		i := int(n.Add(1) - 1)
		return registry.BenchmarkPrompt{
			Text:  sc.Prompt(i),
			Check: func(content string) bool { return sc.Check(i, content) },
		}
	}
}

// rateDrainTimeout is how long rate-mode runs may keep draining outstanding
// requests after the offering window closes, on top of --duration.
const rateDrainTimeout = 5 * time.Minute

// benchmarkTimeout gives each wave request up to 120s, plus a floor of 10
// minutes for the whole command.
func benchmarkTimeout(totalRequests int) time.Duration {
	t := time.Duration(totalRequests) * 120 * time.Second
	if t < 10*time.Minute {
		t = 10 * time.Minute
	}
	return t
}

// benchmarkCommandTimeout returns the wave-mode context budget for a command:
// every wave request across all formats, models, and scenarios gets 120s,
// with a 10-minute floor.
func benchmarkCommandTimeout(formats, models, scenarios, iterations, concurrency int) time.Duration {
	if scenarios == 0 {
		scenarios = 1
	}
	return benchmarkTimeout(formats * models * scenarios * iterations * concurrency)
}
