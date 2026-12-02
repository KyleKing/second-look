// Package measure counts the lines of a pull request whose diff is not on this laptop.
package measure

import (
	"context"
	"fmt"

	"github.com/kyleking/aragonite/diff"
	"github.com/kyleking/aragonite/forge/github"

	"github.com/kyleking/second-look/internal/rate"
)

// Of is one API read per call, so a caller measuring a queue bounds how many run at once.
func Of(ctx context.Context, dir, repository string, number int) (rate.Size, error) {
	patch, err := github.PRDiff(ctx, dir, repository, number)
	if err != nil {
		return rate.Size{}, fmt.Errorf("reading the diff of %s#%d: %w", repository, number, err)
	}

	d := diff.Parse(patch)

	readings, refs, err := rate.Read(ctx, d)
	if err != nil {
		return rate.Size{}, fmt.Errorf("measuring %s#%d: %w", repository, number, err)
	}

	return rate.Measure(d, readings, refs), nil
}
