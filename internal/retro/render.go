package retro

import (
	"fmt"
	"strings"
)

const lineWidth = 100

// Render is the rows as a person reads them: one block per comment, with what
// the author changed and what the thread did, and a count of outcomes last.
func Render(rows []Row) string {
	if len(rows) == 0 {
		return "no reviews in that window\n"
	}

	var out strings.Builder

	counts := map[string]int{}

	for i := range rows {
		r := &rows[i]
		counts[r.Outcome]++

		fmt.Fprintf(&out, "%s#%d  %s  %s\n", r.Repository, r.Number, r.At.Format("2006-01-02"), where(r))
		fmt.Fprintf(&out, "  %s", r.Outcome)

		if r.SkipReason != "" {
			fmt.Fprintf(&out, " (%s)", r.SkipReason)
		}

		out.WriteString(threadWord(r) + "\n")

		if r.StagedBody != "" && r.Outcome != Unchanged {
			fmt.Fprintf(&out, "    staged  %s\n", flat(r.StagedBody))
		}

		if r.Body != "" {
			fmt.Fprintf(&out, "    body    %s\n", flat(r.Body))
		}

		if r.Note != "" {
			fmt.Fprintf(&out, "    note    %s\n", flat(r.Note))
		}

		if r.Thread != nil {
			for _, p := range r.Thread.Replies {
				fmt.Fprintf(&out, "    @%s  %s\n", p.Author, flat(p.Body))
			}
		}
	}

	fmt.Fprintf(&out, "\n%s\n", tally(counts))

	return out.String()
}

func where(r *Row) string {
	switch {
	case r.Path != "":
		return fmt.Sprintf("%s:%d", r.Path, r.Line)
	case r.Reply:
		return "reply"
	default:
		return r.ID
	}
}

func threadWord(r *Row) string {
	switch {
	case r.Unread != "":
		return "  (thread unread: " + r.Unread + ")"
	case r.Thread == nil:
		return ""
	}

	parts := []string{}
	if r.Thread.Resolved {
		parts = append(parts, "resolved")
	}

	if n := len(r.Thread.Replies); n > 0 {
		parts = append(parts, fmt.Sprintf("%d replies", n))
	}

	if len(parts) == 0 {
		return "  (no answer yet)"
	}

	return "  (" + strings.Join(parts, ", ") + ")"
}

func tally(counts map[string]int) string {
	var parts []string

	for _, k := range []string{Unchanged, Edited, Added, Skipped, Later, Discarded} {
		if counts[k] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", counts[k], k))
		}
	}

	return strings.Join(parts, ", ")
}

func flat(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > lineWidth {
		return string(r[:lineWidth-1]) + "…"
	}

	return s
}
