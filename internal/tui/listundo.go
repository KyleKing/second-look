package tui

import (
	"slices"

	tea "charm.land/bubbletea/v2"
)

// undone is one thing esc threw away and how to bring it back.
type undone struct {
	review bool
	do     func() tea.Cmd
}

func (l *List) keep(u undone) {
	if u.review {
		l.forgetReview()
	}

	l.undo = append(l.undo, u)
}

func (l *List) forgetReview() {
	l.undo = slices.DeleteFunc(l.undo, func(u undone) bool { return u.review })
}

func (l *List) reverse() tea.Cmd {
	if len(l.undo) == 0 {
		l.say("nothing to go back to", false)

		return nil
	}

	last := l.undo[len(l.undo)-1]
	l.undo = l.undo[:len(l.undo)-1]

	return last.do()
}

// dropFilter is esc on a narrowed queue.
func (l *List) dropFilter() {
	if query, tab := l.filter.query, l.at; query != "" {
		l.keep(undone{do: func() tea.Cmd {
			cmd := l.switchTo(tab)
			l.filter.query = query
			l.filter.input.SetValue(query)
			l.rebuild()

			return cmd
		}})
	}

	l.clearFilter()
}

// dropFocus is esc on a queue focused on one repository.
func (l *List) dropFocus() tea.Cmd {
	repo := l.focused
	l.keep(undone{do: func() tea.Cmd {
		l.focused = repo
		l.rebuild()

		return l.focusChanged("", repo)
	}})

	return l.unfocus()
}
