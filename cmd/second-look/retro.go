package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/kyleking/second-look/internal/artifact"
	"github.com/kyleking/second-look/internal/history"
	"github.com/kyleking/second-look/internal/prepared"
	"github.com/kyleking/second-look/internal/retro"
	"github.com/kyleking/second-look/internal/threads"
)

var (
	errUsageRetro = errors.New("usage: second-look retro [<pr>] [--since 30d] [--json]")
	errBadSince   = errors.New("--since takes a count and a unit, such as 12h, 30d, or 2w")
	errUnread     = errors.New("pull requests could not be read from GitHub, so their threads are missing")
	errNoRepoHere = errors.New("this directory names no repository; use owner/repo#number")
)

const (
	defaultSince = 30 * 24 * time.Hour
	minSince     = 2
)

// retroCmd sets what was staged against what posted, for every review in the
// window. It reads GitHub for the threads, one GraphQL query per pull request.
func retroCmd(ctx context.Context, args []string, stdout io.Writer) error {
	f, window, asJSON, err := parseRetroArgs(ctx, args)
	if err != nil {
		return err
	}

	f.Since = time.Now().Add(-window)

	rows, err := retro.Collect(ctx, f, func(ctx context.Context, owner, repo string, n int) ([]threads.Thread, error) {
		ts, _, err := threads.Fetch(ctx, ".", owner, repo, n)
		if err != nil {
			return nil, fmt.Errorf("reading the threads: %w", err)
		}

		return ts, nil
	})
	if err != nil {
		return fmt.Errorf("collecting the history: %w", err)
	}

	if asJSON {
		if rows == nil {
			rows = []retro.Row{}
		}

		body, err := json.MarshalIndent(rows, "", "  ")
		if err != nil {
			return fmt.Errorf("encoding the rows: %w", err)
		}

		return write(stdout, string(body)+"\n")
	}

	if err := write(stdout, retro.Render(rows)); err != nil {
		return err
	}

	return unreadError(rows)
}

func parseRetroArgs(ctx context.Context, args []string) (retro.Filter, time.Duration, bool, error) {
	var (
		f      retro.Filter
		asJSON bool
		window = defaultSince
	)

	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == jsonArg:
			asJSON = true
		case a == "--since" && i+1 < len(args):
			i++

			d, err := parseSince(args[i])
			if err != nil {
				return f, 0, false, err
			}

			window = d
		default:
			r, err := parseRef(a)
			if err != nil || f.Number != 0 {
				return f, 0, false, errUsageRetro
			}

			f.Owner, f.Repo, f.Number = r.owner, r.repo, r.number
		}
	}

	if f.Number != 0 && f.Owner == "" {
		name := currentRepo(ctx)
		if name == "" {
			return f, 0, false, errNoRepoHere
		}

		f.Owner, f.Repo, _ = strings.Cut(name, "/")
	}

	return f, window, asJSON, nil
}

// unreadError fails the run when a pull request's threads could not be read, so
// a half-answer does not look like a whole one.
func unreadError(rows []retro.Row) error {
	seen := map[string]bool{}

	for i := range rows {
		if rows[i].Unread != "" {
			seen[rows[i].Repository+"#"+strconv.Itoa(rows[i].Number)] = true
		}
	}

	if len(seen) == 0 {
		return nil
	}

	return fmt.Errorf("%w: %d of them", errUnread, len(seen))
}

// parseSince reads 12h, 30d, or 2w: a count and a unit.
func parseSince(s string) (time.Duration, error) {
	const (
		day  = 24 * time.Hour
		week = 7 * day
	)

	units := map[string]time.Duration{"h": time.Hour, "d": day, "w": week}

	if len(s) < minSince {
		return 0, errBadSince
	}

	n, err := strconv.Atoi(s[:len(s)-1])
	unit, ok := units[s[len(s)-1:]]

	if err != nil || n <= 0 || !ok {
		return 0, fmt.Errorf("%q: %w", s, errBadSince)
	}

	return time.Duration(n) * unit, nil
}

// discardKept records a staged review in the history and then removes it, so
// what an agent drafted and its author never posted still teaches something.
func discardKept(r *prepared.Review) error {
	if r.Broken == "" {
		review, err := artifact.Load(r.Path)
		if err != nil {
			return fmt.Errorf("recording %s before it goes: %w", r.Where(), err)
		}

		if err := history.Discarded(review); err != nil {
			return fmt.Errorf("recording %s before it goes: %w", r.Where(), err)
		}
	}

	if err := prepared.Discard(r); err != nil {
		return fmt.Errorf("discarding %s: %w", r.Where(), err)
	}

	return nil
}
