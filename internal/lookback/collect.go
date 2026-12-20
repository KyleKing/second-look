package lookback

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// ErrNoRepos reports a request naming no repository to read.
var ErrNoRepos = errors.New("no repositories to collect")

// Repo is a local clone to read, named by its remote.
type Repo struct {
	Name string
	Path string
}

// Request is what to collect. Authors match as case-insensitive substrings of
// the commit's "Name <email>", so a login matches a GitHub noreply address.
type Request struct {
	Window  Window
	Authors []string
	Repos   []Repo
}

// CollectCommits reads the first-parent commits of each repo's default branch
// that landed in the window and were written by one of the authors. Escapes
// come from git and, when slop-strata is on PATH, from its aftermath. Only
// commits the store has no complete aftermath for go to slop-strata.
func CollectCommits(ctx context.Context, req Request, store *Store) (*Ledger, error) {
	if len(req.Repos) == 0 {
		return nil, ErrNoRepos
	}

	led := &Ledger{
		Mode: ModeCommit, Window: req.Window, Authors: req.Authors,
		Commits: []Commit{}, Escapes: []Escape{}, Notes: []string{}, Made: time.Now().UTC(),
	}

	missing := false

	for _, r := range req.Repos {
		led.Repos = append(led.Repos, r.Name)

		part, err := collectRepo(ctx, r, req, store)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", r.Name, err)
		}

		missing = missing || part.noSlopStrata
		led.Commits = append(led.Commits, part.commits...)
		led.Escapes = append(led.Escapes, part.escapes...)
		led.Notes = append(led.Notes, part.notes...)
	}

	if missing {
		led.Notes = append(led.Notes,
			ErrNoSlopStrata.Error()+": aftermath (killed_7d, follow_up_fix, reworked_by) skipped")
	}

	return led, nil
}

type repoPart struct {
	commits      []Commit
	escapes      []Escape
	notes        []string
	noSlopStrata bool
}

func collectRepo(ctx context.Context, r Repo, req Request, store *Store) (repoPart, error) {
	ref, err := defaultRef(ctx, r.Path)
	if err != nil {
		return repoPart{}, err
	}

	all, err := firstParentLog(ctx, r.Name, r.Path, ref, req.Window.Since)
	if err != nil {
		return repoPart{}, err
	}

	mine := inWindow(all, req)
	known := map[string]bool{}

	for i := range mine {
		known[mine[i].SHA] = true
	}

	var part repoPart

	found := gitEscapes(all)
	for i := range found {
		if known[found[i].Target] {
			part.escapes = append(part.escapes, found[i])
		}
	}

	scored, notes, err := aftermaths(ctx, r, mine, store)
	if errors.Is(err, ErrNoSlopStrata) {
		part.noSlopStrata = true
	} else if err != nil {
		return repoPart{}, err
	}

	part.notes = notes

	for i := range mine {
		if a, ok := scored[mine[i].SHA]; ok {
			mine[i].Aftermath = &a
			part.escapes = addReworks(part.escapes, &mine[i], all)
		}
	}

	part.commits = mine

	return part, nil
}

func inWindow(all []Commit, req Request) []Commit {
	var out []Commit

	for i := range all {
		c := &all[i]
		if c.At.Before(req.Window.Since) || !c.At.Before(req.Window.Until) || !byAuthor(c, req.Authors) {
			continue
		}

		out = append(out, *c)
	}

	return out
}

func byAuthor(c *Commit, authors []string) bool {
	who := strings.ToLower(c.Author + " <" + c.Email + ">")

	return slices.ContainsFunc(authors, func(a string) bool {
		return strings.Contains(who, strings.ToLower(a))
	})
}

// aftermaths returns the aftermath of every commit that has one, reading the
// store first and asking slop-strata only for the rest. A commit slop-strata
// cannot score gets a note instead.
func aftermaths(ctx context.Context, r Repo, commits []Commit, store *Store) (map[string]Aftermath, []string, error) {
	got := map[string]Aftermath{}

	var (
		pairs []Pair
		notes []string
	)

	for i := range commits {
		c := &commits[i]
		if a, ok := store.Aftermath(r.Name, c.SHA); ok {
			got[c.SHA] = a

			continue
		}

		if c.Parent == "" {
			notes = append(notes,
				fmt.Sprintf("%s %s: a root commit has no parent to score against", r.Name, short(c.SHA)))

			continue
		}

		pairs = append(pairs, Pair{Base: c.Parent, Rev: c.SHA})
	}

	if len(pairs) == 0 {
		return got, notes, nil
	}

	scored, err := scoreAftermath(ctx, r.Path, pairs)
	if err != nil {
		return got, notes, err
	}

	for _, p := range pairs {
		s := scored[p.Rev]
		if s.Aftermath == nil {
			notes = append(notes, fmt.Sprintf("%s %s: no aftermath: %s", r.Name, short(p.Rev), s.Err))

			continue
		}

		store.SaveAftermath(r.Name, p.Rev, *s.Aftermath)
		got[p.Rev] = *s.Aftermath
	}

	return got, notes, nil
}

// addReworks turns the commits slop-strata says repaired or reverted c into
// escapes, skipping any git already found.
func addReworks(escapes []Escape, c *Commit, all []Commit) []Escape {
	for _, w := range c.Aftermath.ReworkedBy {
		if !w.Revert && w.Kind != KindFix {
			continue
		}

		if slices.ContainsFunc(escapes, func(e Escape) bool { return e.Target == c.SHA && e.By == w.SHA }) {
			continue
		}

		kind := KindFix
		if w.Revert {
			kind = KindRevert
		}

		at := c.At.AddDate(0, 0, w.DaysAfter)
		if by := byPrefix(all, w.SHA); by != nil {
			at = by.At
		}

		escapes = append(escapes, Escape{
			Repo: c.Repo, Target: c.SHA, By: w.SHA, Kind: kind, Source: SourceSlopStrata,
			Reason: fmt.Sprintf("rewrote %d of its lines", w.Killed), Subject: w.Subject, FoundAt: at,
		})
	}

	return escapes
}
