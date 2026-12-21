package cmd

import (
	"context"
	"fmt"
	"os"

	"llm-api-test/internal/config"
	"llm-api-test/internal/guard"
)

// withGuard attaches the configured per-run limits to ctx so every HTTP
// client call is checked against them.
func withGuard(ctx context.Context, cfg *config.Config) context.Context {
	return guard.WithContext(ctx, guard.New(cfg.Limits))
}

// checkOutPath refuses to overwrite an existing -o target unless --force is
// set. It must run before any network request so a refused overwrite cannot
// spend tokens.
func checkOutPath() error {
	if outPath == "" || forceOut {
		return nil
	}
	if _, err := os.Stat(outPath); err == nil {
		return fmt.Errorf("%s already exists; use --force to overwrite", outPath)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("stat %s: %w", outPath, err)
	}
	return nil
}
