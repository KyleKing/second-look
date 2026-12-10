package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/kyleking/second-look/internal/diag/scan"
	"github.com/kyleking/second-look/internal/get"
	"github.com/kyleking/second-look/internal/tui"
)

const (
	baseFlag  = "--base"
	rulesVerb = "context"
)

// checkRunner runs a checker in the review's checkout. Only the Q chord calls
// it, so opening, staging, and prefetching a review never run one.
func checkRunner(t get.Target, work string) tui.CheckRun {
	return func(ctx context.Context, req tui.CheckRequest) tui.CheckResult {
		if req.Kind == tui.CheckContext {
			return detestRules(ctx, work, req.Paths)
		}

		base, err := get.MergeBase(ctx, t)
		if err != nil {
			return tui.CheckResult{Text: fmt.Sprintf("not run: %v", err), Failed: true}
		}

		argv := []string{"slop-strata", "change", "--rev", req.Head, baseFlag, base}
		if req.Kind == tui.CheckProve {
			argv = []string{"detest", "prove", "-head", req.Head, "-base", base}
			if req.Subject != "" {
				argv = append(argv, "-subject", req.Subject)
			}
		}

		return result(scan.Request(ctx, work, argv))
	}
}

// detestRules skips a checkout with no .detest/, which detest would answer as
// no rules applying and read as a clean change.
func detestRules(ctx context.Context, work string, paths []string) tui.CheckResult {
	if _, err := os.Stat(filepath.Join(work, ".detest")); err != nil {
		return tui.CheckResult{Skip: "this checkout has no .detest/, so there are no rules to apply"}
	}

	return result(scan.Request(ctx, work, append([]string{"detest", rulesVerb, "--"}, paths...)))
}

func result(r scan.Report) tui.CheckResult {
	return tui.CheckResult{Text: r.Text, Failed: r.Failed}
}
