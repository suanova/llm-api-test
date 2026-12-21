package cmd

import (
	"fmt"

	"github.com/spf13/cobra"

	"llm-api-test/internal/report"
)

func newReportCmd() *cobra.Command {
	var outDir string
	var baselines []string
	var supplier string
	var channel string
	cmd := &cobra.Command{
		Use:   "report [report.json ...]",
		Short: "Export a standard acceptance package (scorecard, E-4 diff CSV, sanitized evidence)",
		Long: `Combine machine-readable reports produced by -o with a deterministic
acceptance package:

  llm-api-test report --out-dir acceptance/run1 \
    compat.json sanity.json gate.json cache.json --baseline baseline-compat.json

The output directory must not exist (each run uses a new work directory).`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			exitCode = runReport(cmd, args, outDir, baselines, supplier, channel)
			return nil
		},
	}
	cmd.Flags().StringVar(&outDir, "out-dir", "", "directory to write scorecard.json, diffs.csv and evidence/ (required; must not exist)")
	cmd.Flags().StringArrayVar(&baselines, "baseline", nil, "baseline report JSON file (repeatable) used for diff comparison")
	cmd.Flags().StringVar(&supplier, "supplier", "", "supplier name recorded in the scorecard")
	cmd.Flags().StringVar(&channel, "channel", "", "channel name recorded in the scorecard")
	return cmd
}

func runReport(cmd *cobra.Command, inputs []string, outDir string, baselines []string, supplier, channel string) int {
	out, errOut := cmd.OutOrStdout(), cmd.ErrOrStderr()
	if outDir == "" {
		fmt.Fprintln(errOut, "report: --out-dir is required")
		return 2
	}
	if len(inputs) == 0 {
		fmt.Fprintln(errOut, "report: at least one report JSON file is required")
		return 2
	}
	res, err := report.Export(report.Options{
		OutDir:    outDir,
		Inputs:    inputs,
		Baselines: baselines,
		Supplier:  supplier,
		Channel:   channel,
	})
	if err != nil {
		fmt.Fprintf(errOut, "report: %v\n", err)
		return 2
	}
	fmt.Fprintf(out, "wrote %s: report.md, decision-record.md, diffs (%d rows), evidence (%d files), evidence.zip\n", res.OutDir, res.DiffRows, res.EvidenceFiles)
	return 0
}
