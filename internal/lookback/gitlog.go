package lookback

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	recordSep = "\x1e"
	fieldSep  = "\x1f"
	logFormat = recordSep + "%H" + fieldSep + "%P" + fieldSep + "%aN" + fieldSep + "%aE" + fieldSep +
		"%cI" + fieldSep + "%s" + fieldSep + "%b" + fieldSep
	logFields = 8

	numstatCols = 3
)

var errNoDefaultBranch = errors.New(
	"no default branch found (tried origin/HEAD, origin/main, origin/master, main, master)")

var conventional = regexp.MustCompile(`^(\w+)(?:\(([^)]*)\))?!?: `)

func git(ctx context.Context, dir string, args ...string) (string, error) {
	//nolint:gosec // the arguments are constants and values this package built
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)

	var stderr bytes.Buffer

	cmd.Stderr = &stderr

	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}

	return string(out), nil
}

// defaultRef names the ref holding the repository's default branch: the
// remote-tracking one when the clone has it, so unpushed local commits do not
// count as landed.
func defaultRef(ctx context.Context, dir string) (string, error) {
	candidates := []string{"origin/main", "origin/master", "main", "master"}
	if out, err := git(ctx, dir, "symbolic-ref", "--short", "refs/remotes/origin/HEAD"); err == nil {
		candidates = slices.Insert(candidates, 0, strings.TrimSpace(out))
	}

	for _, ref := range candidates {
		if _, err := git(ctx, dir, "rev-parse", "--verify", "--quiet", ref+"^{commit}"); err == nil {
			return ref, nil
		}
	}

	return "", errNoDefaultBranch
}

// firstParentLog reads every first-parent commit of ref committed at or after
// since, newest first, with the lines each changed against its first parent.
func firstParentLog(ctx context.Context, repo, dir, ref string, since time.Time) ([]Commit, error) {
	out, err := git(ctx, dir, "log", "--first-parent", "--numstat", "--no-color",
		"--since="+since.Format(time.RFC3339), "--format="+logFormat, ref)
	if err != nil {
		return nil, err
	}

	var commits []Commit

	for rec := range strings.SplitSeq(out, recordSep) {
		if strings.TrimSpace(rec) == "" {
			continue
		}

		c, err := parseRecord(repo, rec)
		if err != nil {
			return nil, err
		}

		commits = append(commits, c)
	}

	return commits, nil
}

func parseRecord(repo, rec string) (Commit, error) {
	f := strings.SplitN(rec, fieldSep, logFields)
	if len(f) != logFields {
		return Commit{}, fmt.Errorf("%w: %q", errBadLog, rec)
	}

	at, err := time.Parse(time.RFC3339, f[4])
	if err != nil {
		return Commit{}, fmt.Errorf("reading the date of %s: %w", f[0], err)
	}

	parent, _, _ := strings.Cut(f[1], " ")
	c := Commit{
		Repo: repo, SHA: f[0], Parent: parent, Author: f[2], Email: f[3], At: at,
		Subject: f[5], Body: f[6],
	}

	if m := conventional.FindStringSubmatch(c.Subject); m != nil {
		c.Type, c.Scope = strings.ToLower(m[1]), m[2]
	} else if strings.HasPrefix(c.Subject, "Revert \"") {
		c.Type = KindRevert
	}

	c.Files, c.Added, c.Removed = numstat(f[7])

	return c, nil
}

var errBadLog = errors.New("unreadable git log record")

// numstat totals the lines of `git log --numstat`. A binary file shows "-" and
// counts as a file with no lines.
func numstat(s string) (int, int, int) {
	var files, added, removed int

	for line := range strings.Lines(s) {
		cols := strings.Split(strings.TrimRight(line, "\n"), "\t")
		if len(cols) != numstatCols {
			continue
		}

		files++

		a, _ := strconv.Atoi(cols[0]) //nolint:errcheck // "-" marks a binary file and counts as zero
		r, _ := strconv.Atoi(cols[1]) //nolint:errcheck // same

		added += a
		removed += r
	}

	return files, added, removed
}
