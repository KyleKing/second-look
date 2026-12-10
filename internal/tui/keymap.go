package tui

import (
	"charm.land/bubbles/v2/key"
	"github.com/kyleking/aragonite/tui/keyhint"
)

// The keymap is a motion grammar rather than a key per destination. `]` or `[`
// followed by an object names a motion, `n` and `N` repeat it either way, and
// `.` repeats the last change. Two things follow: `n` keeps the meaning it has
// everywhere else, and an object added later costs no key.
//
// Every chord is a plain letter followed by another, for the same reason: ctrl+c,
// ctrl+d, ctrl+s, and ctrl+z belong to the terminal and Meta chords do not
// survive tmux and ssh intact, so a modifier is the one binding that cannot be
// relied on. `m` then r, d, or x restamps a comment and `z` then a, R, or M
// folds a note, which leaves both irreversible restamps behind a deliberate
// pair of keys rather than under one letter next to the motion keys.
// Leaving is called the same thing on every screen, so the three footers that
// offer it cannot drift.
const (
	foldVerb    = "fold"
	openVerb    = "open"
	rawVerb     = "raw"
	quitWord    = "quit"
	replyWord   = "reply"
	editWord    = "edit"
	backWord    = "back"
	commentWord = "comment"
	refreshKey  = "ctrl+l"
	// The old refresh, which answers with where it went for one release.
	ctrlR = "ctrl+r"
	// The in-place editor's put-back. It lived on ctrl+r until the editor
	// became a vim field, whose normal mode answers ctrl+r with redo; ctrl+g
	// is free in both of the field's modes and reserved by no family key.
	putBackKey = "ctrl+g"
	// The word for the space tick on every screen here.
	readTick    = "read"
	spaceKey    = "space"
	tabKey      = "tab"
	enterKey    = "enter"
	escKey      = "esc"
	walkKeys    = "j/k"
	fileNoun    = "file"
	hunkNoun    = "hunk"
	stopNoun    = "stop"
	chapterNoun = "chapter"
	featureNoun = "feature"
	draftWord   = "draft"
	topWord     = "top"
	publishWord = "publish"
	// The page of what is shown opens on the family's view prefix.
	lookKey = "\\"
)

type keyMap struct {
	Up         key.Binding
	Down       key.Binding
	Callers    key.Binding
	Callees    key.Binding
	HalfUp     key.Binding
	PeekUp     key.Binding
	PeekDown   key.Binding
	HalfDown   key.Binding
	Top        key.Binding
	Bottom     key.Binding
	Forward    key.Binding
	Backward   key.Binding
	Again      key.Binding
	Reverse    key.Binding
	Repeat     key.Binding
	NextNote   key.Binding
	PrevNote   key.Binding
	Edit       key.Binding
	Write      key.Binding
	Marker     key.Binding
	Note       key.Binding
	Shell      key.Binding
	Checkout   key.Binding
	State      key.Binding
	Ready      key.Binding
	Draft      key.Binding
	Skip       key.Binding
	Todo       key.Binding
	Later      key.Binding
	Resolve    key.Binding
	Dispatch   key.Binding
	Trouble    key.Binding
	Advisories key.Binding
	Hover      key.Binding
	Label      key.Binding
	Restage    key.Binding
	Seen       key.Binding
	Search     key.Binding
	Files      key.Binding
	Look       key.Binding
	Branch     key.Binding
	Yank       key.Binding
	Order      key.Binding
	Tour       key.Binding
	Outline    key.Binding
	Fold       key.Binding
	Zed        key.Binding
	Structure  key.Binding
	OnlyNew    key.Binding
	Round      key.Binding
	Suggest    key.Binding
	Range      key.Binding
	More       key.Binding
	Less       key.Binding
	Accept     key.Binding
	Ask        key.Binding
	Check      key.Binding
	Publish    key.Binding
	Open       key.Binding
	Merge      key.Binding
	React      key.Binding
	Help       key.Binding
	// EndPane is the one key a pane does not get. It is the chord that ends a
	// program which will not leave on its own, chosen because the terminal
	// convention already says hard quit with it.
	EndPane key.Binding
	// Back leaves whatever has the keyboard without leaving the screen. It is
	// esc alone: q shares Quit's binding, and a prompt that reads q as a cancel
	// cannot be typed a word containing one.
	Back key.Binding
	Quit key.Binding
	// SendSet is the agent pane's hand-off key: the owed todo set, or the
	// draft instruction where the review is still empty.
	SendSet key.Binding
	// DropQueued drops the last message staged for the agent.
	DropQueued key.Binding
	// SwitchPane takes tab from NextNote while the agent pane is open.
	SwitchPane key.Binding
	Transcript key.Binding
	// Interrupt stops the turn the pane's agent is running without ending the
	// session, the gentler half of what EndPane does to the pane's program.
	Interrupt key.Binding
	// JumpBack and JumpForward walk the jump list. A terminal sends tab for
	// ctrl+i, so tab walks forward too, but only once ctrl+o has left a place
	// ahead, and otherwise keeps its own job.
	JumpBack    key.Binding
	JumpForward key.Binding
}

func defaultKeyMap() keyMap {
	return keyMap{
		Up:      key.NewBinding(key.WithKeys("k", upKey), key.WithHelp(walkKeys, "line")),
		Down:    key.NewBinding(key.WithKeys("j", downKey), key.WithHelp(walkKeys, "line")),
		Callers: key.NewBinding(key.WithKeys("h", "left"), key.WithHelp("h/l", "side")),
		Callees: key.NewBinding(key.WithKeys("l", "right"), key.WithHelp("h/l", "side")),
		HalfUp:  key.NewBinding(key.WithKeys("ctrl+u"), key.WithHelp("ctrl+u/d", "half page")),
		PeekUp: key.NewBinding(
			key.WithKeys("ctrl+y", "shift+up"), key.WithHelp("ctrl+y/e", "scroll a line"),
		),
		PeekDown: key.NewBinding(
			key.WithKeys("ctrl+e", "shift+down"), key.WithHelp("ctrl+y/e", "scroll a line"),
		),
		HalfDown:    key.NewBinding(key.WithKeys("ctrl+d"), key.WithHelp("ctrl+u/d", "half page")),
		Top:         key.NewBinding(key.WithKeys("g", homeKey), key.WithHelp("gg/G", "top, bottom")),
		Bottom:      key.NewBinding(key.WithKeys("G", endKey), key.WithHelp("gg/G", "top, bottom")),
		Forward:     key.NewBinding(key.WithKeys("]"), key.WithHelp("]", "go")),
		Backward:    key.NewBinding(key.WithKeys("["), key.WithHelp("[", "go back")),
		Again:       key.NewBinding(key.WithKeys("n"), key.WithHelp("n", "again")),
		Reverse:     key.NewBinding(key.WithKeys("N"), key.WithHelp("N", "back")),
		Repeat:      key.NewBinding(key.WithKeys("."), key.WithHelp(".", "repeat")),
		NextNote:    key.NewBinding(key.WithKeys(tabKey), key.WithHelp(tabKey, "next")),
		PrevNote:    key.NewBinding(key.WithKeys("shift+tab"), key.WithHelp("shift+tab", "previous")),
		Edit:        key.NewBinding(key.WithKeys("e"), key.WithHelp("e", "edit")),
		Write:       key.NewBinding(key.WithKeys("i"), key.WithHelp("i", commentWord)),
		Marker:      key.NewBinding(key.WithKeys("F"), key.WithHelp("F", "fixme into the source")),
		Note:        key.NewBinding(key.WithKeys("E"), key.WithHelp("E", "note")),
		Shell:       key.NewBinding(key.WithKeys("!"), key.WithHelp("!", "shell")),
		Checkout:    key.NewBinding(key.WithKeys("C"), key.WithHelp("C", "check out")),
		State:       key.NewBinding(key.WithKeys("m"), key.WithHelp("m", "state")),
		Ready:       key.NewBinding(key.WithKeys("r"), key.WithHelp("r", "ready")),
		Draft:       key.NewBinding(key.WithKeys("d"), key.WithHelp("d", "draft")),
		Skip:        key.NewBinding(key.WithKeys("x"), key.WithHelp("x", "skip")),
		Todo:        key.NewBinding(key.WithKeys("t"), key.WithHelp("t", "hand back")),
		Later:       key.NewBinding(key.WithKeys("J"), key.WithHelp("J", "later")),
		Resolve:     key.NewBinding(key.WithKeys("R"), key.WithHelp("R", "resolve")),
		Dispatch:    key.NewBinding(key.WithKeys("T"), key.WithHelp("T", "agent")),
		Seen:        key.NewBinding(key.WithKeys(spaceKey), key.WithHelp(spaceKey, readTick)),
		Search:      key.NewBinding(key.WithKeys("/"), key.WithHelp("/", "search")),
		Files:       key.NewBinding(key.WithKeys("f"), key.WithHelp("f", "files")),
		Look:        key.NewBinding(key.WithKeys(lookKey), key.WithHelp(lookKey, "what is shown")),
		Branch:      key.NewBinding(key.WithKeys("b"), key.WithHelp("b", "branch")),
		Yank:        key.NewBinding(key.WithKeys("Y"), key.WithHelp("Y", "yank path:line")),
		Trouble:     key.NewBinding(key.WithKeys("X"), key.WithHelp("X", "trouble")),
		Advisories:  key.NewBinding(key.WithKeys("L"), key.WithHelp("L", "ask about a lockfile")),
		Hover:       key.NewBinding(key.WithKeys("K"), key.WithHelp("K", "what is this")),
		Label:       key.NewBinding(key.WithKeys("l"), key.WithHelp("l", "labels")),
		Restage:     key.NewBinding(key.WithKeys(refreshKey), key.WithHelp(refreshKey, "restage")),
		Order:       key.NewBinding(key.WithKeys("O"), key.WithHelp("O", "order")),
		Tour:        key.NewBinding(key.WithKeys("p"), key.WithHelp("p", "tour")),
		Outline:     key.NewBinding(key.WithKeys("I"), key.WithHelp("I", "outline")),
		Fold:        key.NewBinding(key.WithKeys("w"), key.WithHelp("w", "whitespace")),
		Zed:         key.NewBinding(key.WithKeys("z"), key.WithHelp("z", "fold")),
		Structure:   key.NewBinding(key.WithKeys("W"), key.WithHelp("W", "no code changed")),
		OnlyNew:     key.NewBinding(key.WithKeys("U"), key.WithHelp("U", "only what is new")),
		Round:       key.NewBinding(key.WithKeys("H"), key.WithHelp("H", "since a round")),
		Suggest:     key.NewBinding(key.WithKeys("s"), key.WithHelp("s", "suggest")),
		Range:       key.NewBinding(key.WithKeys("v", "V"), key.WithHelp("v", "visual range")),
		More:        key.NewBinding(key.WithKeys("+"), key.WithHelp("+", "more context")),
		Less:        key.NewBinding(key.WithKeys("-"), key.WithHelp("-", "less context")),
		Accept:      key.NewBinding(key.WithKeys(enterKey), key.WithHelp(enterKey, "accept")),
		Ask:         key.NewBinding(key.WithKeys("A"), key.WithHelp("A", "ask the agent")),
		Check:       key.NewBinding(key.WithKeys("Q"), key.WithHelp("Q", "a checker")),
		Publish:     key.NewBinding(key.WithKeys("P"), key.WithHelp("P", publishWord)),
		Open:        key.NewBinding(key.WithKeys("o"), key.WithHelp("o", "on GitHub")),
		Merge:       key.NewBinding(key.WithKeys("M"), key.WithHelp("M", "merge")),
		React:       key.NewBinding(key.WithKeys(","), key.WithHelp(",", "react")),
		Help:        key.NewBinding(key.WithKeys("?"), key.WithHelp("?", "help")),
		EndPane:     key.NewBinding(key.WithKeys("ctrl+\\"), key.WithHelp("ctrl+\\", "end the pane's program")),
		Back:        key.NewBinding(key.WithKeys(escKey), key.WithHelp(escKey, "back")),
		Quit:        key.NewBinding(key.WithKeys("q", ctrlCKey, escKey), key.WithHelp("q", quitWord)),
		SendSet:     key.NewBinding(key.WithKeys("ctrl+t"), key.WithHelp("ctrl+t", "hand the todos over")),
		DropQueued:  key.NewBinding(key.WithKeys("ctrl+w"), key.WithHelp("ctrl+w", "drop the last queued")),
		SwitchPane:  key.NewBinding(key.WithKeys(tabKey), key.WithHelp(tabKey, "the pane or the diff")),
		Transcript:  key.NewBinding(key.WithKeys(upKey, "k"), key.WithHelp(upKey, "the transcript")),
		Interrupt:   key.NewBinding(key.WithKeys("ctrl+x"), key.WithHelp("ctrl+x", "interrupt the turn")),
		JumpBack:    key.NewBinding(key.WithKeys("ctrl+o"), key.WithHelp("ctrl+o", "back")),
		JumpForward: key.NewBinding(key.WithKeys("ctrl+i"), key.WithHelp("ctrl+i", "forward")),
	}
}

// objects are what `]` and `[` accept. The letter is the first letter of the
// thing, and the order is the order they appear in a review; the bracket
// itself again is the chapter, as a section is in vim.
func objects(bracket string) [][2]string {
	return [][2]string{
		{bracket, chapterNoun},
		{"s", stopNoun},
		{"h", hunkNoun},
		{"f", fileNoun},
		{"c", commentWord},
		{"t", "thread"},
		{"u", "unread hunk"},
		{"p", "problem"},
		{"a", "ask"},
		{"r", "round"},
	}
}

// states are what m accepts, and folds what z accepts. Both are shown while the
// chord waits, so the second key never has to be remembered.
func states() [][2]string {
	return [][2]string{{"r", "ready"}, {"d", draftWord}, {"t", "todo"}, {"x", "skip"}, {"J", "later"}}
}

// lookObjects are what \ accepts: the questions the renderers answer
// together, each toggled on its own, the views that sit off the cycle, and a
// second \ which walks to the next view, the family's view prefix doubled.
func lookObjects() [][2]string {
	return [][2]string{
		{"g", "grammar"},
		{"i", "the images here"},
		{"s", "side by side"},
		{"w", "wrap"},
		{"p", "the next preset of those"},
		{"t", "threads"},
		{"c", "the comments"},
		{lookKey, "the next view"},
	}
}

// branchObjects are what b accepts: the branches and their checks, and
// deleting this one, which asks first.
func branchObjects() [][2]string {
	return [][2]string{
		{"b", "the checkout's branches and CI"},
		{"d", "delete the branch, after a confirm"},
	}
}

// goObjects are what g accepts: gg keeps the top it always was, d and r ask
// the language server where a name on the line is declared and read, c draws
// the call graph of the function the line is in, f opens the file itself in
// $EDITOR at the line the cursor is on, and i is the card about the pull
// request.
func goObjects() [][2]string {
	return [][2]string{
		{"g", topWord},
		{"d", "where defined"},
		{"r", "where used"},
		{"c", "who calls, who is called"},
		{"f", "the file"},
		{"i", "info about the pull request"},
	}
}

func foldObjects() [][2]string {
	return [][2]string{{"a", "fold this"}, {"i", "invert all"}, {"R", "open all"}, {"M", "fold all"}}
}

// events are what the second key of the publish chord can say the review is.
// There is no key for "send it as whatever it already says": what a review is
// posted as is the decision the confirmation exists to take, and a second P
// would take it without naming it.
func events() [][2]string {
	return [][2]string{
		{"a", "approve"},
		{"r", "request changes"},
		{"c", commentWord},
	}
}

// publishObjects are what P accepts: the three events a review posts as, then
// the one comment under the cursor on its own. Nothing leaves on one key; the
// page names what goes out and the second key sends it.
func publishObjects() [][2]string {
	return append(events(), [2]string{"p", "post this comment now"})
}

// helpTree is the legend the help key opens, read a page at a time: the root
// page is what a key does, and a key that waits on a second press carries that
// page under it rather than a row spelling the chord out. Those pages are the
// same tables the chords caption with while they wait, so a key added to one
// lands in the other.
//
// Rounds is what the H chord was last told it can pick, empty where the review
// has been read at one head, so its hint opens a page only when there is one
// to show.
func helpTree(rounds [][2]string) []keyhint.Hint {
	return []keyhint.Hint{
		{What: "moving", Head: true},
		{Key: walkKeys, What: "a line"},
		{Key: "ctrl+d/u", What: "half a page"},
		{Key: "ctrl+e/y", What: "scroll a line"},
		{What: "shift+up/down do the same"},
		{Key: "gg/G", What: "the ends"},
		{Key: "]", What: "go to", Kids: asHints(objects("]"))},
		{Key: "[", What: "go back", Kids: asHints(objects("["))},
		{Key: "n/N", What: "the same, or back"},
		{Key: "ctrl+o/i", What: "back and forward through jumps"},
		{What: "tab goes forward too once ctrl+o has left a place ahead"},
		{Key: ".", What: "the last change"},
		{Key: tabKey, What: "what wants a decision"},
		{Key: "shift+tab", What: "and back"},
		{Key: "/", What: "search"},
		{What: "tab in the prompt narrows a search to hunks not yet read"},
		{What: "what is shown", Head: true},
		{Key: lookKey, What: "views, threads, comments, and looks", Kids: asHints(lookObjects())},
		{Key: "z", What: "folds, the frame", Kids: zPage()},
		{Key: "f", What: "files matching a pattern"},
		{What: "! drops its matches instead: *.go !*_test.go keeps the go that is not tests"},
		{Key: "p", What: "the tour, or the plain screen"},
		{Key: "I", What: "the outline of chapters, and back"},
		{What: "tab in the outline lists the features and the files they share"},
		{Key: "O", What: "the diff's own order"},
		{Key: "w", What: "whitespace"},
		{Key: "W", What: "no code changed"},
		{Key: "U", What: "only what is new"},
		{Key: "H", What: "since a round", Kids: asHints(rounds)},
		{What: "the code", Head: true},
		{Key: "X", What: "trouble"},
		{Key: "K", What: "what is this"},
		{Key: "g", What: "go", Kids: asHints(goObjects())},
		{What: "in a gc card: j/k a node, h/l a side, za its call sites, enter opens it, gc centers on it"},
		{Key: "L", What: "the lockfile"},
		{Key: "A", What: "ask the agent", Kids: asHints(allAskObjects())},
		{Key: "Q", What: "a checker, its output to the review note", Kids: asHints(checkObjects())},
		{What: "A on an open V range asks about the range, kept in [plan]"},
		{What: "marking", Head: true},
		{Key: spaceKey, What: "read: mark the hunk read"},
		{Key: "r/d/t/x/J", What: "a state on the comment or thread here: ready, draft, todo, skip, later"},
		{Key: "m", What: "a state, the same as the bare letter", Kids: asHints(states())},
		{What: "writing", Head: true},
		{Key: "i", What: "a comment, or on a thread a reply"},
		{What: "on a file's heading it is about the file, anchored to its first line"},
		{Key: "s", What: "a suggestion"},
		{Key: "v/V", What: "a range"},
		{Key: "Y", What: "yank path:line"},
		{Key: "F", What: "fixme into the source"},
		{Key: "+/-", What: "context"},
		{Key: "e", What: "edit what is here: a comment, the review's prose"},
		{Key: "E", What: "editing a note"},
		{Key: "!", What: "a shell"},
		{What: "writing is vim, esc twice keeps it; enter saves, ctrl+j a new line; ctrl+t swaps in an agent's"},
		{What: "the agent pane", Head: true},
		{Key: "T", What: "opens it, or comes back to it"},
		{Key: tabKey, What: "between the pane and the diff, keeping both"},
		{Key: upKey, What: "from the prompt to the transcript's blocks"},
		{Key: walkKeys, What: "a block, enter or za folds it, zR/zM all of them"},
		{Key: "]]/[[", What: "the next or previous turn"},
		{Key: "o", What: "the file and line a block names, in the diff"},
		{Key: "i/esc", What: "back to the prompt"},
		{Key: "ctrl+t", What: "the todos, or on an empty review, ask for a draft"},
		{Key: "ctrl+x", What: "interrupt the turn; ctrl+\\ ends the session"},
		{What: "conversations", Head: true},
		{Key: "R", What: "resolve the thread, with r/t/x its other verdicts"},
		{Key: ",", What: "a reaction", Kids: asHints(reactObjects())},
		{What: "the same key takes a reaction back; z then a folds a thread"},
		{What: "the request", Head: true},
		{Key: refreshKey, What: "restage"},
		{Key: "C", What: "check out"},
		{Key: "b", What: "branches", Kids: asHints(branchObjects())},
		{Key: "P", What: "publish: submit, or post one", Kids: asHints(publishObjects())},
		{Key: "l", What: "labels, picked from the repository's"},
		{Key: "o", What: "on GitHub"},
		{Key: "M", What: "merge"},
		{What: "leaving", Head: true},
		{Key: "?/esc", What: "this, or back"},
		{Key: escKey, What: "the queue, once nothing else is open"},
		{Key: "ctrl+\\", What: "end a pane"},
		{Key: "q", What: quitWord},
	}
}

// zPage is the z chord's own legend: the keys that put the cursor's line where
// it is wanted in the frame, then the folds, which is the order the two
// questions come up.
func zPage() []keyhint.Hint {
	return append([]keyhint.Hint{
		{What: "the line at", Head: true},
		{Key: "z", What: "the middle"},
		{Key: "t", What: "the top"},
		{Key: "b", What: "the bottom"},
		{What: foldVerb, Head: true},
	}, asHints(foldObjects())...)
}
