package lookback

import (
	"fmt"
	"slices"
	"strings"
)

const dateLayout = "2006-01-02"

// Render is the ledger as text: each repository's commits newest first, each
// followed by what pointed at it, then the notes.
func Render(l *Ledger) string {
	var b strings.Builder

	fmt.Fprintf(&b, "lookback (%s mode) %s to %s, %d repositories, %d commits, %d escapes\n",
		l.Mode, l.Window.Since.Format(dateLayout), l.Window.Until.Format(dateLayout),
		len(l.Repos), len(l.Commits), len(l.Escapes))

	byTarget := map[string][]Escape{}
	for i := range l.Escapes {
		e := &l.Escapes[i]
		byTarget[e.Target] = append(byTarget[e.Target], *e)
	}

	for _, repo := range slices.Sorted(slices.Values(l.Repos)) {
		renderRepo(&b, repo, l.Commits, byTarget)
	}

	if len(l.Notes) > 0 {
		b.WriteString("\nnotes\n")

		for _, n := range l.Notes {
			b.WriteString("  " + n + "\n")
		}
	}

	return b.String()
}

func renderRepo(b *strings.Builder, repo string, commits []Commit, byTarget map[string][]Escape) {
	var mine []*Commit

	for i := range commits {
		if commits[i].Repo == repo {
			mine = append(mine, &commits[i])
		}
	}

	if len(mine) == 0 {
		return
	}

	fmt.Fprintf(b, "\n%s (%d commits)\n", repo, len(mine))

	for _, c := range mine {
		fmt.Fprintf(b, "  %s %s %s  +%d -%d", short(c.SHA), c.At.Format(dateLayout), c.Subject, c.Added, c.Removed)

		if a := c.Aftermath; a != nil && a.Killed7d > 0 {
			fmt.Fprintf(b, "  killed %d in 7d", a.Killed7d)
		}

		b.WriteString("\n")

		escapes := byTarget[c.SHA]
		for i := range escapes {
			e := &escapes[i]
			fmt.Fprintf(b, "    %s by %s (%s, %s): %s\n", e.Kind, short(e.By), e.Source, e.Reason, e.Subject)
		}
	}
}
