package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/kyleking/aragonite/cache"

	"github.com/kyleking/second-look/internal/checkouts"
	"github.com/kyleking/second-look/internal/ghrun"
	"github.com/kyleking/second-look/internal/lookback"
)

var (
	errUsageLookback = errors.New("usage: second-look lookback collect [--since 7d] [--until now] " +
		"[--author <name>]... [--repo owner/name]... [--json]")
	errBadWhen    = errors.New("takes a count and a unit (12h, 7d, 2w) or a date (2026-12-13)")
	errNoAuthor   = errors.New("could not read your GitHub login from gh; pass --author")
	errNoSuchRepo = errors.New("is not a repository gh repo-dashboard scanned")
)

const defaultLookbackWindow = 7 * 24 * time.Hour

type lookbackFlags struct {
	since, until string
	authors      []string
	repos        []string
	asJSON       bool
}

// lookbackCmd dispatches `second-look lookback <verb>`. Collect is the only
// verb; pull request mode will arrive as another way to fill the same ledger.
func lookbackCmd(ctx context.Context, args []string, stdout io.Writer) error {
	if len(args) == 0 || args[0] != "collect" {
		return errUsageLookback
	}

	return lookbackCollect(ctx, args[1:], stdout)
}

func parseLookbackFlags(args []string) (lookbackFlags, error) {
	var f lookbackFlags

	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == jsonArg {
			f.asJSON = true

			continue
		}

		if i+1 >= len(args) {
			return f, errUsageLookback
		}

		i++

		switch a {
		case "--since":
			f.since = args[i]
		case "--until":
			f.until = args[i]
		case "--author":
			f.authors = append(f.authors, args[i])
		case "--repo":
			f.repos = append(f.repos, args[i])
		default:
			return f, errUsageLookback
		}
	}

	return f, nil
}

// parseWhen reads a point in time as a span back from now (7d) or a date.
func parseWhen(s string, now time.Time) (time.Time, error) {
	if d, err := parseSince(s); err == nil {
		return now.Add(-d), nil
	}

	t, err := time.ParseInLocation("2006-01-02", s, now.Location())
	if err != nil {
		return time.Time{}, fmt.Errorf("%q %w", s, errBadWhen)
	}

	return t, nil
}

func lookbackCollect(ctx context.Context, args []string, stdout io.Writer) error {
	f, err := parseLookbackFlags(args)
	if err != nil {
		return err
	}

	now := time.Now()
	win := lookback.Window{Since: now.Add(-defaultLookbackWindow), Until: now}

	if f.since != "" {
		if win.Since, err = parseWhen(f.since, now); err != nil {
			return fmt.Errorf("--since %w", err)
		}
	}

	if f.until != "" {
		if win.Until, err = parseWhen(f.until, now); err != nil {
			return fmt.Errorf("--until %w", err)
		}
	}

	login := ""
	if len(f.authors) == 0 || len(f.repos) == 0 {
		if f.authors, login, err = defaultAuthors(ctx, f.authors); err != nil {
			return err
		}
	}

	repos, err := lookbackRepos(ctx, f.repos, login)
	if err != nil {
		return err
	}

	led, err := lookback.CollectCommits(ctx,
		lookback.Request{Window: win, Authors: f.authors, Repos: repos}, openLookbackStore())
	if err != nil {
		return fmt.Errorf("collecting the commits: %w", err)
	}

	if f.asJSON {
		body, err := json.MarshalIndent(led, "", "  ")
		if err != nil {
			return fmt.Errorf("encoding the ledger: %w", err)
		}

		return write(stdout, string(body)+"\n")
	}

	return write(stdout, lookback.Render(led))
}

func openLookbackStore() *lookback.Store {
	d, err := cache.UserDiskCache(appName)
	if err != nil {
		return lookback.OpenStore(nil)
	}

	return lookback.OpenStore(d)
}

// defaultAuthors fills in the signed-in user when no author was named: their
// login, display name, and public email, any of which may be what git recorded.
// It returns the login, which also names the owner of the default repositories.
func defaultAuthors(ctx context.Context, given []string) ([]string, string, error) {
	out, err := ghrun.Output(ctx, ".", "api", "user")
	if err != nil {
		return nil, "", fmt.Errorf("%w: %w", errNoAuthor, err)
	}

	var who struct {
		Login string `json:"login"`
		Name  string `json:"name"`
		Email string `json:"email"`
	}

	if err := json.Unmarshal(out, &who); err != nil || who.Login == "" {
		return nil, "", errNoAuthor
	}

	if len(given) > 0 {
		return given, who.Login, nil
	}

	authors := []string{who.Login}
	for _, a := range []string{who.Name, who.Email} {
		if a != "" {
			authors = append(authors, a)
		}
	}

	return authors, who.Login, nil
}

// lookbackRepos resolves --repo names against the dashboard's scan, or with
// none given, takes every scanned repository owned by login.
func lookbackRepos(ctx context.Context, named []string, login string) ([]lookback.Repo, error) {
	scanned, err := checkouts.Remotes(ctx, checkouts.Dashboard())
	if err != nil {
		return nil, fmt.Errorf("listing repositories: %w", err)
	}

	var out []lookback.Repo

	if len(named) == 0 {
		for _, r := range scanned {
			if owner, _, _ := strings.Cut(r.Name, "/"); strings.EqualFold(owner, login) {
				out = append(out, lookback.Repo{Name: r.Name, Path: r.Path})
			}
		}

		return out, nil
	}

	for _, n := range named {
		found := false

		for _, r := range scanned {
			if strings.EqualFold(r.Name, n) {
				out = append(out, lookback.Repo{Name: r.Name, Path: r.Path})
				found = true

				break
			}
		}

		if !found {
			return nil, fmt.Errorf("%q %w", n, errNoSuchRepo)
		}
	}

	return out, nil
}
