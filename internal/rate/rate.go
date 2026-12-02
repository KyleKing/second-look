// Package rate reads the structural pass over a diff: what each hunk weighs in
// the reading order, and how many lines of the change are code.
package rate

import (
	"context"

	"github.com/kyleking/aragonite/diff"
	"github.com/kyleking/aragonite/seen"

	"github.com/kyleking/second-look/internal/structure"
)

const (
	weightSignature = 40
	weightNew       = 12
	weightDeleted   = 8
	weightGained    = 25
	weightHunk      = 1
)

// Read makes the structural pass over a diff and answers in the order
// seen.Hunks lists its hunks, so one caller can measure the change and another
// can say which hunks changed no code. Both sides of every hunk come from the
// patch, so nothing here reads a working copy.
func Read(ctx context.Context, d *diff.Diff) ([]structure.Reading, []seen.Ref, error) {
	refs := seen.Hunks(d)
	hs := make([]structure.Hunk, 0, len(refs))

	for _, r := range refs {
		before, after := d.Sides(r.Path, r.Hunk)
		hs = append(hs, structure.Hunk{Path: r.Path, Before: before, After: after})
	}

	readings, err := structure.ReadAll(ctx, hs)
	if err != nil {
		//nolint:wrapcheck // ReadAll's error already names the fragment
		return nil, nil, err
	}

	return readings, refs, nil
}

// HunkCost weighs one hunk against another. An unparsed hunk weighs nothing,
// because putting it first on a guess is worse than leaving it where it was.
func HunkCost(r structure.Reading) int {
	if !r.Parsed || r.Change.Cosmetic() {
		return 0
	}

	sum := weightHunk + len(r.Gained)*weightGained

	switch r.Kind {
	case structure.KindSignature:
		sum += weightSignature
	case structure.KindNew:
		sum += weightNew
	case structure.KindDeleted:
		sum += weightDeleted
	case structure.KindBody:
	}

	return sum
}
