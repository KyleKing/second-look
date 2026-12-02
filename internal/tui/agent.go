package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"github.com/kyleking/aragonite/tui/vimtext"

	"github.com/kyleking/second-look/internal/acp"
)

// AgentStarter opens an agent session over ACP, loading the one the review
// records where the agent supports resuming it. Which adapter the argv starts
// is the caller's config, not the screen's.
type AgentStarter func(ctx context.Context, loadID string) (*acp.Session, error)

// WithAgent lets T open a live session over the todo set rather than run the
// dispatch command: the transcript sits in a pane under the diff and enter
// talks to it. Where no agent is configured the dispatcher stays the hand-off.
func WithAgent(start AgentStarter) Option {
	return func(m *Model) { m.agentStart = start }
}

// WithDraftPrompt names what the pane's hand-off key asks an agent to do with
// an empty review instead of second-look's own default, for a config that
// already has a skill of its own to point the agent at by name.
func WithDraftPrompt(prompt string) Option {
	return func(m *Model) { m.draftText = prompt }
}

// errAgentEnded marks a session that stopped on its own or on ctrl+\, so the
// title can say ended rather than repeat a nil error as silence.
var errAgentEnded = errors.New("the agent ended")

const (
	// Pane fraction ctrl+u/d moves the transcript by.
	scrollHalf = 2
	// What a transcript line yields to the frame's edge.
	agentPad = 2
	// The prompt grows to agentInputMax rows before it scrolls: room for a
	// paragraph, while the transcript keeps the rest of the pane.
	agentInputMax = 4
)

// agentUpMsg is the session the adapter just opened, or why it would not.
type agentUpMsg struct {
	s   *acp.Session
	err error
}

// agentWakeMsg is a streamed piece landing on the transcript; the pane reads
// Entries fresh, so the wake only has to say look again.
type agentWakeMsg struct{}

// agentTurnMsg is a prompt answered, with the adapter's word for how the turn
// stopped and the text that was sent so a refused one can be queued again.
type agentTurnMsg struct {
	reason string
	err    error
	sent   string
}

// agentGoneMsg is the adapter ending, with its stderr where it did not end
// cleanly.
type agentGoneMsg struct{ err error }

// agentTickMsg is the working line's second hand: it re-arms while a turn is
// in flight so the clock beside it moves, and stops itself once it ends.
type agentTickMsg struct{}

const agentTickEvery = time.Second

// watchAgent wakes the pane when a streamed piece lands or the adapter ends.
func watchAgent(s *acp.Session) tea.Cmd {
	return func() tea.Msg {
		select {
		case <-s.Changed():
			return agentWakeMsg{}
		case err := <-s.Dead():
			return agentGoneMsg{err: err}
		}
	}
}

// askAgent is T where a live session is the hand-off: it brings the pane up
// over the agent and leaves the first word to the person. The todo set and
// the draft instruction go on the pane's own key (ctrl+t) rather than firing
// on open, because a key that also spends a turn is a key that cannot be
// pressed just to look.
func (m *Model) askAgent() tea.Cmd {
	if m.agent != nil && m.agentDead != nil {
		m.agent.Close()
		m.agent, m.agentDead = nil, nil
		m.agentSince, m.agentCancel = time.Time{}, nil
	}

	if m.agent == nil {
		if m.agentLoading {
			return nil
		}

		start, load := m.agentStart, m.review.Agent.Session
		m.agentLoading = true
		m.say("bringing the agent up…", false)

		return func() tea.Msg {
			s, err := start(context.Background(), load)

			return agentUpMsg{s: s, err: err}
		}
	}

	m.openAgent()

	return tea.Batch(watchAgent(m.agent), m.agentClock())
}

// agentDraft is the instruction ctrl+t sends on a review with nothing staged
// and nothing owed: the agent's own where the config names one, second-look's
// default otherwise. A review already carrying a comment keeps the plain
// refusal instead: the key hands back what is owed, it does not redo a review
// in progress.
func (m *Model) agentDraft() string {
	if m.draftText != "" {
		return m.draftText
	}

	return defaultDraftPrompt(m.review.Owner, m.review.Repo, m.review.Number)
}

// defaultDraftPrompt is what T sends an agent when no [[agent]] names its own
// draft prompt. It points at second-look's own skill rather than naming a
// private one, since that is the contract every adapter can follow without
// this project knowing what any particular agent calls its own wrapper.
func defaultDraftPrompt(owner, repo string, number int) string {
	return fmt.Sprintf(
		"Review %s/%s#%d. Run `second-look skill` for the contract: read the diff with "+
			"`second-look get`, stage findings as draft comments with `second-look comment add`, "+
			"and write the review's own note saying what you read and ran. Everything you stage "+
			"is a draft for the person at this keyboard to read before anything posts.",
		owner, repo, number)
}

// agentUp seats the session the adapter opened and drains anything staged
// while there was none to ask.
func (m *Model) agentUp(msg agentUpMsg) tea.Cmd {
	m.agentLoading = false

	if msg.err != nil {
		m.say(fmt.Sprintf("starting the agent: %v", msg.err), true)

		return nil
	}

	m.agent = msg.s
	m.openAgent()
	m.j.Event(ctxReview, "agent", msg.s.Name())

	if id := msg.s.ID(); id != m.review.Agent.Session {
		m.review.Agent.Session = id
		m.save(msg.s.Name() + " is listening")
	} else {
		m.say(msg.s.Name()+" is listening", false)
	}

	return tea.Batch(watchAgent(msg.s), m.pumpAgent())
}

// openAgent brings the pane up over the session, scrolled to its end, and
// focuses the prompt: a pane reopened after esc takes a line the same as one
// just started, and a fresh input listens to nothing until it is focused.
func (m *Model) openAgent() {
	if m.agentOpen {
		m.agentView.away = false

		return
	}

	m.agentOpen = true
	m.agentOff = 0
	m.agentView = paneView{folds: m.agentView.folds}
	m.showing = nil

	if m.agentIn == nil {
		m.agentIn = m.newField("",
			vimtext.WithID("agent"),
			vimtext.WithPrompt("❯ "),
			vimtext.WithPlaceholder("talk to "+m.agent.Name()),
			vimtext.WithHeight(1, agentInputMax))
	}
}

// agentHandoff is ctrl+t in the pane: the owed set goes over as the prompt,
// with the set file written where a hand-off always records it; a review with
// nothing staged and nothing owed is asked to draft from the diff instead.
// A store that fails does not stop the ask: the file is the record, not the
// channel.
func (m *Model) agentHandoff() tea.Cmd {
	switch owed := m.review.Todos(); {
	case len(owed) > 0:
		if _, err := m.writeSet(); err != nil {
			m.say(err.Error(), true)

			return nil
		}

		m.say(fmt.Sprintf("handing %s over", plural(len(owed), "todo")), false)

		return m.enqueueAgent(m.setText())
	case len(m.review.Comments) == 0:
		m.say(fmt.Sprintf("asking %s to draft the review…", m.agent.Name()), false)

		return m.enqueueAgent(m.agentDraft())
	default:
		m.say("nothing is owed; m then t marks a comment first", false)

		return nil
	}
}

// enqueueAgent stages a message for the session. The queue is the shape a
// running turn takes: nothing typed is eaten, and it sends when the agent is
// next free rather than when it was typed.
func (m *Model) enqueueAgent(text string) tea.Cmd {
	m.agentQueue = append(m.agentQueue, text)

	return m.pumpAgent()
}

// pumpAgent puts the head of the queue on the wire where the session can take
// it; the agentSending flag marks one dispatched so a second pump cannot
// start a parallel turn before Prompt marks the session busy.
func (m *Model) pumpAgent() tea.Cmd {
	if m.agent == nil || m.agentDead != nil || m.agentSending ||
		len(m.agentQueue) == 0 || m.agent.Busy() {
		return nil
	}

	m.agentSending = true
	m.agentSince = time.Now()
	text := m.agentQueue[0]
	m.agentQueue = m.agentQueue[1:]

	return tea.Batch(m.askSession(m.agent, text), m.agentClock())
}

// askSession asks text of the session and reports the turn back when it
// stops. The turn's own context is what ctrl+x cancels, so an agent that
// never answers its cancel notification still loses the wait.
func (m *Model) askSession(s *acp.Session, text string) tea.Cmd {
	ctx, cancel := context.WithCancel(m.ctx)
	m.agentCancel = cancel

	return func() tea.Msg {
		reason, err := s.Prompt(ctx, text)

		return agentTurnMsg{reason: reason, err: err, sent: text}
	}
}

// agentClock arms the tick that moves the working line's clock. It is nil
// while one is already armed, so callers can offer it without checking.
func (m *Model) agentClock() tea.Cmd {
	if m.agentTicking {
		return nil
	}

	m.agentTicking = true

	return tea.Tick(agentTickEvery, func(time.Time) tea.Msg { return agentTickMsg{} })
}

// agentTicked answers the clock's beat: re-arm it while a turn is in flight
// so the working line's second hand keeps moving, and let it lapse once the
// turn ends or the pane closes.
func (m *Model) agentTicked() tea.Cmd {
	m.agentTicking = false
	if m.agentOpen && m.agent != nil && m.agentDead == nil && (m.agent.Busy() || m.agentSending) {
		return m.agentClock()
	}

	return nil
}

// interruptAgent is ctrl+x: cancel the context the turn's Prompt waits on so
// the wait ends whatever the agent does, and send session/cancel so the agent
// can stop the work itself where it honors it.
func (m *Model) interruptAgent() tea.Cmd {
	if m.agent == nil || m.agentDead != nil || (!m.agent.Busy() && !m.agentSending) {
		return nil
	}

	if m.agentCancel != nil {
		m.agentCancel()
	}

	s, ctx := m.agent, m.ctx
	m.say("interrupting the turn…", false)

	return func() tea.Msg {
		//nolint:errcheck // the wait is already over; this is the agent's own chance to stop
		_ = s.Cancel(ctx)

		return nil
	}
}

// sendLine is enter in the pane: the typed message stages for the agent,
// sending now where it is free or when the turn in flight ends. A message
// that cannot go stays in the field.
func (m *Model) sendLine(typed string) tea.Cmd {
	text := strings.TrimSpace(typed)
	if text == "" {
		m.agentIn.Reset("")

		return nil
	}

	if m.agentDead != nil {
		m.agentIn.Reset(typed)
		m.say("the agent has ended; T starts it again", true)

		return nil
	}

	m.agentIn.Reset("")

	return m.enqueueAgent(text)
}

// agentGone is the adapter ending: the transcript stays readable, the queue
// stays staged, and T spawns again over the recorded id.
func (m *Model) agentGone(err error) {
	m.agentDead = err
	m.agentSending = false
	m.agentSince, m.agentCancel = time.Time{}, nil
	if m.agentDead == nil {
		m.agentDead = errAgentEnded
	}

	m.say(fmt.Sprintf("%v", m.agentDead), errors.Is(err, errAgentEnded))
}

// agentTurned is a prompt answered. The transcript carries what streamed; the
// footer hears only a refusal or a crash. A refused send — the queue raced a
// turn it thought was over — goes back on the queue rather than being lost.
func (m *Model) agentTurned(msg agentTurnMsg) {
	m.agentSending = false
	m.agentSince, m.agentCancel = time.Time{}, nil

	if errors.Is(msg.err, acp.ErrBusy) {
		m.agentQueue = append([]string{msg.sent}, m.agentQueue...)

		return
	}

	switch {
	case msg.err != nil:
		m.say(fmt.Sprintf("the turn ended badly: %v", msg.err), true)
	case msg.reason == "interrupted" || msg.reason == "canceled":
		m.say("the turn was "+msg.reason, false)
	case msg.reason != "" && msg.reason != "end_turn":
		m.say("the turn stopped: "+msg.reason, true)
	}
}

// agentKey gives a pending ask every key but tab, which always reaches the
// diff.
func (m *Model) agentKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	m.say("", false)

	if m.agentView.help {
		m.agentView.help = false

		return m, nil
	}

	if key.Matches(msg, m.keys.SwitchPane) && m.agentView.chord == 0 {
		m.agentView.away = true

		return m, nil
	}

	p := m.agent.Pending()
	if p != nil && m.answerPermit(p, msg) {
		return m, nil
	}

	var cmd tea.Cmd

	switch {
	case key.Matches(msg, m.keys.EndPane):
		m.agent.Close()
	case msg.String() == ctrlCKey:
		cmd, _ = m.leaves(msg)
	case m.restarts(msg):
		cmd = m.askAgent()
	case key.Matches(msg, m.keys.SendSet):
		cmd = m.agentHandoff()
	case key.Matches(msg, m.keys.Interrupt):
		cmd = m.interruptAgent()
	case m.agentView.browse:
		m.browseKey(msg)
	case p != nil:
		m.agentView.browse = true
		m.agentView.pick(m.agentBlocks(m.blockWidth()), maxBlocks)
		m.browseKey(msg)
	default:
		cmd = m.promptPress(msg)
	}

	return m, cmd
}

func (m *Model) agentLive() bool {
	return m.agent != nil && m.agentDead == nil &&
		(m.agent.Pending() != nil || m.agent.Busy() || m.agentSending)
}

// holdsLeave keeps the first press of a leaving key while the agent is live,
// saying why, and lets the same key's second press through.
func (m *Model) disarm(armed string) {
	if m.leaveArmed == armed {
		m.leaveArmed = ""
	}
}

func (m *Model) holdsLeave(k string) bool {
	if !m.agentLive() || m.leaveArmed == k {
		m.leaveArmed = ""

		return false
	}

	m.leaveArmed = k

	what := "is working"
	if m.agent.Pending() != nil {
		what = "is waiting on you"
	}

	m.say(m.agent.Name()+" "+what+" · "+k+" again leaves anyway", false)

	return true
}

// restarts is enter at the prompt, or T with nothing typed, once the agent has ended.
func (m *Model) restarts(msg tea.KeyPressMsg) bool {
	if m.agentDead == nil {
		return false
	}

	if m.agentView.browse {
		return msg.String() == "T"
	}

	return msg.String() == enterKey || (msg.String() == "T" && m.agentIn.Value() == "")
}

func (m *Model) promptPress(msg tea.KeyPressMsg) tea.Cmd {
	switch {
	case key.Matches(msg, m.keys.Transcript) && m.atPromptTop(msg):
		m.agentView.browse = true
		m.agentView.pick(m.agentBlocks(m.blockWidth()), maxBlocks)
	case m.pages(msg):
	case msg.String() == "?" && m.agentIn.Value() == "":
		m.agentView.help = true
	case key.Matches(msg, m.keys.DropQueued) && m.agentIn.Value() == "":
		if n := len(m.agentQueue); n > 0 {
			m.agentQueue = m.agentQueue[:n-1]
		}
	default:
		return m.feedAgent(msg)
	}

	return nil
}

const maxBlocks = int(^uint(0) >> 1)

// atPromptTop lets k leave the prompt only in normal mode, where it is not
// being typed.
func (m *Model) atPromptTop(msg tea.KeyPressMsg) bool {
	if line, _ := m.agentIn.Cursor(); line != 0 {
		return false
	}

	return msg.String() == upKey || m.agentIn.Mode() == vimtext.Normal
}

// feedAgent hands a key or a paste to the prompt: enter sends what it holds,
// and esc out of normal mode leaves a layer with what was typed kept.
func (m *Model) feedAgent(msg tea.Msg) tea.Cmd {
	cmd, end := press(m.agentIn, msg)

	switch {
	case end.saved:
		return m.sendLine(end.text)
	case end.left:
		m.agentIn.Reset(end.text)
		m.leaveAgent()

		// The prompt stays in normal mode where the pane does, so the esc
		// after the one that dropped the queue closes the pane.
		if m.agentOpen && m.vim {
			m.agentIn.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
		}
	}

	return cmd
}

// leaveAgent is esc out of the prompt: it drops what is staged first, and
// closes the pane only once nothing is.
func (m *Model) leaveAgent() {
	if n := len(m.agentQueue); n > 0 {
		m.agentQueue = nil
		m.say("dropped "+plural(n, "queued message"), false)

		return
	}

	m.agentOpen = false
}

// answerPermit takes a digit, which picks its option, and esc, which declines.
// Every other key goes to the pane, so the transcript reads before answering.
func (m *Model) answerPermit(p *acp.Permit, msg tea.KeyPressMsg) bool {
	switch {
	case key.Matches(msg, m.keys.Back):
		p.Decline()
	case len(msg.Text) == 1 && msg.Text[0] >= '1' && int(msg.Text[0]-'0') <= len(p.Options):
		p.Answer(p.Options[msg.Text[0]-'1'].ID)
	default:
		return false
	}

	return true
}
