package tui

import (
	"context"
	"fmt"
	"runtime/debug"
	"strconv"
	"sync"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/kyleking/aragonite/keyusage"
	"github.com/kyleking/aragonite/tui/resume"
)

// Reviewer opens the review the queue was left on. It runs as a command
// because the open reaches the network, so the queue stays drawn while it is
// out.
type Reviewer func(ctx context.Context) (*Model, error)

// Handoff is what the queue was left for, answered by the caller out of
// whatever its own screens recorded. A nil Reviewer quits the shell, which is
// how an action needing the terminal back is performed: a checkout asks about
// uncommitted work on stdin, and two programs cannot own the terminal at once.
type Handoff func() Reviewer

// mode is which screen the shell is drawing.
type mode int

const (
	modeList mode = iota
	// An open in flight keeps the queue on screen, and drops the keys pressed
	// through it: a second enter would put a second open in flight.
	modeOpening
	modeReview
)

// Shell is the queue and the review screen in one program.
//
// They were two, so reading a review tore the queue down and coming back built
// it again: every search paid for twice, and the filter and the cursor lost in
// between.
type Shell struct {
	ctx  context.Context //nolint:containedctx // it bounds the open a chosen row makes
	list *List
	// review is the screen being read, nil until a row is opened and again once
	// it is left.
	review *Model
	open   Handoff
	at     mode

	width  int
	height int
	// failure is what a screen the shell has already left could not finish,
	// which a footer the alternate screen took with it is not.
	failure error
	// parked is the review last left, kept so ctrl+o reopens it where it was.
	parked *Model
	// pending counts reviews whose children are still being stopped, which the
	// program waits for at the end.
	pending sync.WaitGroup
	// queue is set when a review with no queue behind it was left with esc,
	// which the caller answers by opening the queue.
	queue bool
	// root is set where esc has nowhere to go: a review with no queue to open.
	root bool
	// j is the usage recorder, nil-safe everywhere it is read.
	j   *keyusage.Recorder
	use *fresher
}

// NewShell composes the queue and the review screen, so opening a row keeps
// the queue that was behind it.
func NewShell(ctx context.Context, l *List, open Handoff) *Shell {
	return &Shell{ctx: ctx, list: l, open: open, width: minWidth, height: startHeight}
}

// NewReviewShell is the same shell holding one review and no queue, which is
// what a pull request named on the command line opens. Leaving the review ends
// the program, there being nothing behind it, and reports through Outcome.Queue
// when esc was the key so the caller can open the queue.
func NewReviewShell(ctx context.Context, m *Model) *Shell {
	return &Shell{ctx: ctx, review: m, at: modeReview, width: minWidth, height: startHeight}
}

// AtRoot marks a review shell with nothing behind it at all, not even a queue
// to open (a local review), so esc there says q quits rather than ending the
// program: esc backs out a level, and a root has none to back out of.
func (s *Shell) AtRoot() *Shell {
	s.root = true

	return s
}

// WithUsage gives the shell's keys and events somewhere to land, and draws the
// keys seen has not counted lately brighter. A review opened later gets the
// same recorder the queue had, since a sitting is one story. A nil seen
// brightens nothing.
func (s *Shell) WithUsage(rec *keyusage.Recorder, seen *keyusage.Usage) *Shell {
	var tabs []Tab
	if s.list != nil {
		tabs = s.list.tabs
	}

	s.j, s.use = rec, newFresher(seen, tabs)
	if s.list != nil {
		s.list.use = s.use
	}

	if s.review != nil {
		s.review.j, s.review.use = s.j, s.use
	}

	return s
}

// chosenMsg is a list action that asked to leave the screen, which the shell
// answers by asking its caller what that row meant.
type chosenMsg struct{}

// leftMsg is the review screen asking for whatever is behind it. Whether that
// ends the program is the shell's decision rather than the screen's. Esc is set
// when esc asked, which names the queue where q names the exit.
type leftMsg struct{ esc bool }

// resumeMsg is the queue asking for the review it left.
type resumeMsg struct{}

// openedMsg is what the open answered with.
type openedMsg struct {
	review *Model
	err    error
}

// Init starts whichever screen the shell opens on.
func (s *Shell) Init() tea.Cmd {
	if s.at == modeReview {
		return s.review.Init()
	}

	return s.list.Init()
}

// fullMargins gives a resized terminal back its whole height to scroll in, then
// repaints. The renderer's scroll optimization confines a scroll with DECSTBM
// and restores the margins by number, as the height it last drew at. A frame
// flushed just before the resize reaches the terminal after it, so a window
// that grew keeps the old height as its bottom margin, and every newline the
// repaint writes at that row scrolls the page up instead of moving down: the
// page sits rows too high under a footer placed absolutely, and stays there
// until something redraws it. The margins are reset without numbers, which
// means the whole screen at any size, and the cursor is saved around it
// because DECSTBM homes it. The repaint follows, since the one the resize
// asked for may already have drawn inside the stale margins.
func fullMargins() tea.Cmd {
	return tea.Sequence(
		tea.Raw(ansi.SaveCursor+ansi.SetTopBottomMargins(0, 0)+ansi.RestoreCursor),
		tea.ClearScreen,
	)
}

// Update routes one message. Keys reach the screen being read; everything else
// reaches both, since a search answering while a review is open belongs to the
// queue behind it and would otherwise be dropped.
func (s *Shell) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		s.width, s.height = msg.Width, msg.Height
		cmd := s.both(msg)

		return s, tea.Batch(cmd, fullMargins())
	case tea.BlurMsg:
		if s.review != nil {
			s.review.blurred = true
		}

		// A pane left in the background gives its memory back.
		return s, func() tea.Msg {
			debug.FreeOSMemory()

			return nil
		}
	case tea.FocusMsg:
		cmd := s.focused()

		return s, cmd
	case resumeMsg:
		cmd := s.resume()

		return s, cmd
	case chosenMsg:
		cmd := s.opening()

		return s, cmd
	case openedMsg:
		cmd := s.opened(msg)

		return s, cmd
	case leftMsg:
		cmd := s.back(msg.esc)

		return s, cmd
	case tea.KeyPressMsg:
		cmd := s.key(msg)

		return s, cmd
	}

	cmd := s.both(msg)

	return s, cmd
}

func (s *Shell) both(msg tea.Msg) tea.Cmd {
	var cmds []tea.Cmd

	if s.list != nil {
		_, cmd := s.list.Update(msg)
		cmds = append(cmds, cmd)
	}

	if s.review != nil {
		_, cmd := s.review.Update(msg)
		cmds = append(cmds, cmd)
	}

	return tea.Batch(cmds...)
}

func (s *Shell) key(msg tea.KeyPressMsg) tea.Cmd {
	if bare, ok := escaped(msg); ok && !s.typing() {
		return tea.Sequence(s.key(tea.KeyPressMsg{Code: tea.KeyEscape}), s.key(bare))
	}

	switch s.at {
	case modeOpening:
		return nil
	case modeReview:
		if !s.review.writing() {
			s.j.Key(s.review.keyContext(msg), msg.String())
		}

		_, cmd := s.review.Update(msg)

		return cmd
	case modeList:
		if !s.list.filter.typing {
			s.j.Key(s.list.keyContext(), msg.String())
		}

		_, cmd := s.list.Update(msg)

		return cmd
	}

	return nil
}

// escaped splits an alt-held letter back into the escape and the letter, since
// a terminal sends esc then q typed quickly as alt+q and no screen binds alt.
func escaped(msg tea.KeyPressMsg) (tea.KeyPressMsg, bool) {
	if msg.Mod != tea.ModAlt || msg.Code > unicode.MaxASCII || !unicode.IsPrint(msg.Code) || msg.Code == ' ' {
		return msg, false
	}

	return tea.KeyPressMsg{Code: msg.Code, Text: string(msg.Code)}, true
}

// typing is whether a prompt holds the keyboard, where alt is a word motion rather than an escape.
func (s *Shell) typing() bool {
	switch s.at {
	case modeReview:
		return s.review.writing()
	case modeList:
		return s.list.filter.typing
	case modeOpening:
	}

	return false
}

// opening asks the caller what the chosen row meant. A row that means
// something the terminal has to be given back for quits instead.
func (s *Shell) opening() tea.Cmd {
	if s.open == nil {
		return tea.Quit
	}

	open := s.open()
	if open == nil {
		return tea.Quit
	}

	s.at = modeOpening
	ctx := s.ctx

	return tea.Batch(s.list.spinOn(true), func() tea.Msg {
		m, err := open(ctx)

		return openedMsg{review: m, err: err}
	})
}

// opened puts the review on screen, or reports why it could not be read and
// leaves the queue where it was.
func (s *Shell) opened(msg openedMsg) tea.Cmd {
	s.list.spinOn(false)

	if msg.err != nil {
		s.at = modeList
		s.list.say(msg.err.Error(), true)

		return nil
	}

	s.discardParked()
	s.review, s.at = msg.review, modeReview
	s.review.j, s.review.use = s.j, s.use
	s.j.Event("shell", "open", "")
	// The screen is built at the assumed size, and no resize follows an open
	// that nothing outside the program made.
	s.review.Update(tea.WindowSizeMsg{Width: s.width, Height: s.height})
	// Nor does the terminal say again what colors it has, so the review is told
	// what the queue was.
	s.review.seen = s.list.look
	s.review.restyle(stylesAt(s.review.seen))

	return tea.Batch(s.review.Init(), tea.ClearScreen)
}

// back leaves the review for the queue behind it, which is the queue that was
// there: nothing is searched again and the filter is where it was left.
func (s *Shell) back(esc bool) tea.Cmd {
	// A submit that failed is not un-failed by the next review going well, so
	// it is kept for the exit code as well as said once in the queue's footer.
	failed := s.review.failure
	if failed != nil {
		s.failure = failed
	}

	s.j.Since("shell", "leave", s.review.built)

	if s.list == nil {
		if esc && s.root {
			s.review.say(rootEsc, false)

			return nil
		}

		s.queue = esc
		if esc {
			s.review.park()
		}

		return tea.Quit
	}

	s.review.park()
	s.parked, s.review, s.at = s.review, nil, modeList
	s.list.keep(undone{review: true, do: func() tea.Cmd { return func() tea.Msg { return resumeMsg{} } }})

	if failed != nil {
		s.list.say(failed.Error(), true)
	} else if esc {
		s.list.say("ctrl+o goes back to #"+strconv.Itoa(s.parked.review.Number), false)
	}

	s.list.spinOn(false)

	return tea.Batch(tea.ClearScreen, s.list.resumed())
}

// Park hands the shell a review left in an earlier one, for ctrl+o to reopen.
func (s *Shell) Park(m *Model) *Shell {
	if m != nil {
		s.parked = m
		if s.list != nil {
			s.list.keep(undone{review: true, do: func() tea.Cmd { return func() tea.Msg { return resumeMsg{} } }})
		}
	}

	return s
}

func (s *Shell) resume() tea.Cmd {
	s.review, s.parked, s.at = s.parked, nil, modeReview
	s.review.j, s.review.use = s.j, s.use
	s.review.Update(tea.WindowSizeMsg{Width: s.width, Height: s.height})
	s.review.seen = s.list.look
	s.review.restyle(stylesAt(s.review.seen))
	s.review.say("", false)

	return tea.Batch(s.review.resume(), tea.ClearScreen)
}

// discardParked ends the parked review's children off the update loop, since a
// slow one must not hold the screen.
func (s *Shell) discardParked() {
	closing := s.parked
	if closing == nil {
		return
	}

	s.parked = nil
	if s.list != nil {
		s.list.forgetReview()
	}

	s.pending.Add(1)

	go func() {
		defer s.pending.Done()
		closing.close()
	}()
}

// focused asks the head question that was held while nobody was looking.
func (s *Shell) focused() tea.Cmd {
	if s.review == nil {
		return nil
	}

	s.review.blurred = false
	if !s.review.headDue {
		return nil
	}

	s.review.headDue = false

	return s.review.checkHead()
}

// View draws the screen being read. An open in flight keeps the queue on
// screen, whose footer says which row is being opened.
func (s *Shell) View() tea.View {
	var v tea.View
	if s.at == modeReview {
		v = s.review.View()
	} else {
		v = s.list.View()
	}

	v.ReportFocus = true

	return v
}

// Outcome is what the shell was left through, empty for a session that ended
// on the queue.
func (s *Shell) Outcome() Outcome {
	if s.review == nil {
		return Outcome{}
	}

	if s.queue {
		return Outcome{Queue: true, Parked: s.review}
	}

	return Outcome{Checkout: s.review.checkout, Next: s.review.next, Queue: s.queue}
}

// Failure is the action that did not complete, so a submit that failed reaches
// stdout and the exit code rather than only a footer the screen took with it.
func (s *Shell) Failure() error {
	switch {
	case s.review != nil && s.review.failure != nil:
		return s.review.failure
	case s.failure != nil:
		return s.failure
	case s.list != nil:
		return s.list.failure
	}

	return nil
}

// RunShell opens the session and blocks until the person leaves it. Every
// change is written to the artifact as it is made, so quitting loses nothing
// and a crash loses only the keystroke in flight.
func RunShell(s *Shell) (Outcome, error) {
	// Whatever the shell was holding when it ended is holding language servers,
	// which are children of this process and outlive it if nobody ends them.
	defer s.close()

	// The program draws at the depth the faces are fitted to, which inside tmux
	// is not what Bubble Tea would detect on its own.
	p := tea.NewProgram(s, tea.WithColorProfile(terminalProfile()))
	stop := resume.Watch(p)
	defer stop()

	final, err := p.Run()
	if err != nil {
		return Outcome{}, fmt.Errorf("running second-look: %w", err)
	}

	got, ok := final.(*Shell)
	if !ok {
		return Outcome{}, nil
	}

	return got.Outcome(), got.Failure()
}

// close ends what the screens still have running.
func (s *Shell) close() {
	s.pending.Wait()

	// A review handed on to the queue is the next shell's to close.
	if s.review != nil && !s.queue {
		s.review.close()
	}

	if s.parked != nil {
		s.parked.close()
	}
}
