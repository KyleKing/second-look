package lookback

import (
	"regexp"
	"strings"
	"time"
)

// fixWithin is how long after a commit a fix still counts as repairing it.
const fixWithin = 7 * 24 * time.Hour

const minSHAPrefix = 7

var revertedSHA = regexp.MustCompile(`This reverts commit ([0-9a-f]{7,40})`)

// gitEscapes finds the commits that revert or repair another commit in the
// list, which holds every first-parent commit of one repository newest first.
//
// A revert names its target in the body git wrote. A fix points at the nearest
// earlier commit of the same scope inside fixWithin, or at any commit whose SHA
// its message quotes. Commits with no scope are linked only by a quoted SHA.
func gitEscapes(commits []Commit) []Escape {
	var out []Escape

	for i := range commits {
		c := &commits[i]

		switch c.Type {
		case KindRevert:
			out = append(out, revertEscapes(c, commits)...)
		case KindFix:
			out = append(out, fixEscapes(c, commits)...)
		}
	}

	return out
}

func revertEscapes(c *Commit, commits []Commit) []Escape {
	var out []Escape

	for _, m := range revertedSHA.FindAllStringSubmatch(c.Body, -1) {
		if t := byPrefix(commits, m[1]); t != nil {
			out = append(out, escapeOf(c, t, KindRevert, "reverts "+short(t.SHA)))
		}
	}

	return out
}

func fixEscapes(c *Commit, commits []Commit) []Escape {
	text := c.Subject + "\n" + c.Body

	var (
		out    []Escape
		linked = map[string]bool{}
	)

	for i := range commits {
		t := &commits[i]
		if t.SHA == c.SHA || !t.At.Before(c.At) || c.At.Sub(t.At) > fixWithin {
			continue
		}

		if strings.Contains(text, t.SHA[:minSHAPrefix]) {
			linked[t.SHA] = true

			out = append(out, escapeOf(c, t, KindFix, "quotes "+short(t.SHA)))
		}
	}

	if t := nearestSameScope(c, commits); t != nil && !linked[t.SHA] {
		out = append(out, escapeOf(c, t, KindFix, "same scope ("+c.Scope+")"))
	}

	return out
}

func nearestSameScope(c *Commit, commits []Commit) *Commit {
	if c.Scope == "" {
		return nil
	}

	var best *Commit

	for i := range commits {
		t := &commits[i]
		if t.SHA == c.SHA || t.Scope != c.Scope || t.Type == KindRevert ||
			!t.At.Before(c.At) || c.At.Sub(t.At) > fixWithin {
			continue
		}

		if best == nil || t.At.After(best.At) {
			best = t
		}
	}

	return best
}

func byPrefix(commits []Commit, prefix string) *Commit {
	for i := range commits {
		if strings.HasPrefix(commits[i].SHA, prefix) {
			return &commits[i]
		}
	}

	return nil
}

func escapeOf(by, target *Commit, kind, reason string) Escape {
	return Escape{
		Repo: by.Repo, Target: target.SHA, By: by.SHA, Kind: kind, Source: SourceGit,
		Reason: reason, Subject: by.Subject, FoundAt: by.At,
	}
}

func short(sha string) string { return sha[:minSHAPrefix] }
