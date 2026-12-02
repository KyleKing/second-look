package tui

import (
	"image/color"
	"slices"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/kyleking/aragonite/tui/icons"
	"github.com/kyleking/aragonite/tui/keyhint"
)

// spanFace is how one piece of a row is drawn, so a heading can carry its name
// at full weight and the words that qualify it a step back.
type spanFace byte

const (
	faceBase spanFace = iota
	faceBold
	faceBody
	faceMuted
	faceHint
	// An icon draws a glyph in its own color, which the chunk carries.
	faceIcon
	// The fold marker, in the color the agent pane draws its own in.
	faceFold
)

// toggle is whether a row is a fold that is shut or one that is open.
type toggle byte

const (
	toggleShut toggle = iota + 1
	toggleOpen
)

type chunk struct {
	fg   color.Color
	text string
	key  string
	face spanFace
}

// iconSpan is a glyph and the space after it, or nothing where the set draws
// no glyph there.
func iconSpan(g icons.Glyph) chunk {
	return chunk{text: g.Prefix(), face: faceIcon, fg: g.Color}
}

func muted(text string) chunk { return chunk{text: text, face: faceMuted} }

func hintSpan(key, what string) chunk { return chunk{text: what, face: faceHint, key: key} }

func (s chunk) plain() string {
	if s.face == faceHint {
		return s.key + " " + s.text
	}

	return s.text
}

// spanned is a row drawn in pieces. Its text stays the pieces read end to end,
// which is what search and the cursor's own readout take.
func spanned(r row, spans ...chunk) row {
	var b strings.Builder

	for _, s := range spans {
		b.WriteString(s.plain())
	}

	r.text, r.spans = b.String(), spans

	return r
}

// headed is a name, the muted words that qualify it, and the keys that act on it.
func headed(name chunk, words []string, hints ...chunk) []chunk {
	out := []chunk{name}

	if len(words) > 0 {
		out = append(out, muted("  "+strings.Join(words, " · ")))
	}

	for _, h := range hints {
		out = append(out, muted("  "), h)
	}

	return out
}

func (m *Model) spanFace(f spanFace, base lipgloss.Style, dim bool) lipgloss.Style {
	switch {
	case f == faceBase:
		return base
	case f == faceFold:
		return m.styles.hintKey
	case dim:
		return m.styles.behind
	case f == faceBold:
		return m.styles.body.Bold(true)
	case f == faceBody:
		return m.styles.body
	case f == faceIcon:
		return base
	}

	return m.styles.hunk
}

// spanLine draws a row's pieces after its lead, cut to width. A hint that does
// not fit is dropped whole, because half a key reads as a different key.
func (m *Model) spanLine(r row, lead string, base lipgloss.Style, width int, dim bool) string {
	var b strings.Builder

	if r.toggle == toggleShut {
		base, dim = m.styles.behind, true
	}

	// A file's heading sits on a band the frame's width rather than ending in a
	// rule, so files separate by depth and the name is the brightest thing on it.
	band := r.kind == rowFile && !dim
	paint := func(st lipgloss.Style) lipgloss.Style {
		if band {
			return st.Background(m.styles.fileBand.GetBackground())
		}

		return st
	}

	base = paint(base)

	b.WriteString(base.Render(cut(lead, width)))

	used := textWidth(lead)

	for _, s := range fitted(marked(offCursor(r)), width-used) {
		room := width - used
		if room <= 0 {
			break
		}

		if s.face == faceHint {
			drawn, n := m.hintPiece(s, b.String(), room, paint)
			if !r.current || n == 0 {
				break
			}

			b.WriteString(drawn)
			used += n

			continue
		}

		piece := cut(s.text, room)
		face := paint(m.spanFace(s.face, base, dim))

		if s.face == faceIcon && s.fg != nil && !dim {
			face = face.Foreground(s.fg)
		}

		b.WriteString(face.Render(piece))
		used += textWidth(piece)
	}

	switch {
	case band:
		b.WriteString(base.Render(strings.Repeat(" ", max(0, width-used))))
	case ruled(r):
		b.WriteString(m.rule(used, width))
	}

	return b.String()
}

// ruled reports whether a row's text runs on into a rule to the frame's edge.
func ruled(r row) bool { return r.kind == rowFile || r.kind == rowHunk && r.hunk > 0 }

// foldKeys is the za that opens or closes a folded row.
const foldKeys = "za"

// keyed is r as a fold, with za and what it does there drawn after its text
// on the cursor's row, while its text still reads end to end for search.
func keyed(r row, what string) row {
	r.toggle = toggleShut
	if what == foldVerb {
		r.toggle = toggleOpen
	}

	return spanned(r, chunk{text: r.text}, hintSpan(foldKeys, what))
}

// marked is a row's pieces with its fold marker ahead of the first one's text,
// after whatever indent that piece opens with.
func marked(r row) []chunk {
	if r.toggle == 0 || len(r.spans) == 0 {
		return r.spans
	}

	glyph := foldClosed
	if r.toggle == toggleOpen {
		glyph = foldOpen
	}

	first := r.spans[0]
	body := strings.TrimLeft(first.text, " ")
	lead := first
	lead.text = first.text[:len(first.text)-len(body)]
	first.text = body

	out := make([]chunk, 0, len(r.spans)+2)
	if lead.text != "" {
		out = append(out, lead)
	}

	out = append(out, chunk{text: glyph, face: faceFold}, first)

	return append(out, r.spans[1:]...)
}

// offCursor is r without its hints, and the blank that set each apart, unless
// the cursor is on it.
func offCursor(r row) row {
	if r.current {
		return r
	}

	out := make([]chunk, 0, len(r.spans))

	for _, s := range r.spans {
		if s.face != faceHint {
			out = append(out, s)

			continue
		}

		if n := len(out); n > 0 && strings.TrimSpace(out[n-1].text) == "" {
			out = out[:n-1]
		}
	}

	r.spans = out

	return r
}

// fitted is the pieces with the first one after the marker cut so the rest
// fit room whole, since what follows a name is the count saying what a fold
// holds. A hint drawn only on the cursor's row is left out of the sum, being
// dropped whole where it does not fit.
func fitted(spans []chunk, room int) []chunk {
	need, name := 0, -1

	for i, s := range spans {
		if s.face == faceHint {
			continue
		}

		need += textWidth(s.text)

		if name < 0 && s.face != faceFold && strings.TrimSpace(s.text) != "" {
			name = i
		}
	}

	over := need - room
	if over <= 0 || name < 0 {
		return spans
	}

	out := slices.Clone(spans)
	keep := max(1, textWidth(out[name].text)-over)
	out[name].text = cut(out[name].text, keep)

	return out
}

// spanText draws a row's pieces in face, its keys in the hint faces, each
// passed through ground, cut to width. A key that does not fit is dropped
// whole, because half a key reads as a different key.
func (m *Model) spanText(r row, face lipgloss.Style, width int, ground func(lipgloss.Style) lipgloss.Style) string {
	if r.toggle != 0 && len(r.spans) == 0 {
		r = spanned(r, chunk{text: r.text})
	}

	if r.toggle == toggleShut {
		face = m.styles.behind
	}

	if len(r.spans) == 0 {
		return ground(face).Render(cut(r.text, width))
	}

	var b strings.Builder

	used := 0

	for _, s := range fitted(marked(offCursor(r)), width) {
		room := width - used
		if room <= 0 {
			break
		}

		if s.face == faceFold {
			b.WriteString(ground(m.styles.hintKey).Render(s.text))
			used += textWidth(s.text)

			continue
		}

		if s.face == faceHint {
			drawn, n := m.hintPiece(s, b.String(), room, ground)
			if !r.current || n == 0 {
				break
			}

			b.WriteString(drawn)
			used += n

			continue
		}

		piece := cut(s.text, room)
		b.WriteString(ground(face).Render(piece))
		used += textWidth(piece)
	}

	return b.String()
}

// hintPiece is the hint s drawn after drawn, set apart from it, and its width,
// or no width where it does not fit room whole.
func (m *Model) hintPiece(s chunk, drawn string, room int, ground func(lipgloss.Style) lipgloss.Style) (string, int) {
	gap := "  "
	if plain := ansi.Strip(drawn); plain == "" || strings.HasSuffix(plain, " ") {
		gap = ""
	}

	n := textWidth(gap + s.plain())
	if n > room {
		return "", 0
	}

	f := m.hintFaces()
	f.Key, f.Text = ground(f.Key), ground(f.Text)

	return ground(m.styles.hunk).Render(gap) + keyhint.One(f, keyhint.Hint{Key: s.key, What: s.text}), n
}

func (m *Model) hintFaces() keyhint.Styles {
	return keyhint.Styles{Key: m.styles.hintKey, Text: m.styles.hintWord, Bare: true}
}

// rule is the line out to the frame's edge after a heading that has spent used cells.
func (m *Model) rule(used, width int) string {
	rest := width - used - 1
	if rest < ruleFloor {
		return ""
	}

	return m.styles.hunk.Render(" " + strings.Repeat("─", rest))
}
