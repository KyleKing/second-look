package lookback

import "time"

// ModeCommit marks a ledger of first-parent commits on a default branch.
const ModeCommit = "commit"

// Ledger is what one collect run found. Entries are keyed by SHA and the
// ledger is a plain value, so two runs over the same history are equal.
type Ledger struct {
	Mode    string    `json:"mode"`
	Window  Window    `json:"window"`
	Authors []string  `json:"authors"`
	Repos   []string  `json:"repos"`
	Commits []Commit  `json:"commits"`
	Escapes []Escape  `json:"escapes"`
	Notes   []string  `json:"notes"`
	Made    time.Time `json:"collected_at"`
}

// Window is the half-open span [Since, Until) of committer dates.
type Window struct {
	Since time.Time `json:"since"`
	Until time.Time `json:"until"`
}

// Commit is one first-parent commit on a repository's default branch.
type Commit struct {
	Repo      string     `json:"repo"`
	SHA       string     `json:"sha"`
	Parent    string     `json:"-"`
	Subject   string     `json:"subject"`
	Body      string     `json:"-"`
	Author    string     `json:"author"`
	Email     string     `json:"-"`
	At        time.Time  `json:"at"`
	Type      string     `json:"type,omitempty"`
	Scope     string     `json:"scope,omitempty"`
	Files     int        `json:"files"`
	Added     int        `json:"added"`
	Removed   int        `json:"removed"`
	Aftermath *Aftermath `json:"aftermath,omitempty"`
}

// Escape kinds.
const (
	KindFix    = "fix"
	KindRevert = "revert"
)

// Escape sources.
const (
	SourceGit        = "git"
	SourceSlopStrata = "slop-strata"
)

// Escape says a later commit points at an earlier one as the cause of a
// problem. Target is a ledger entry, By is the commit that repaired or undid it.
type Escape struct {
	Repo    string    `json:"repo"`
	Target  string    `json:"target"`
	By      string    `json:"by"`
	Kind    string    `json:"kind"`
	Source  string    `json:"source"`
	Reason  string    `json:"reason"`
	Subject string    `json:"subject"`
	FoundAt time.Time `json:"found_at"`
}

// Aftermath is how much of a commit's added lines later commits reworked, as
// slop-strata measured it over Days days.
type Aftermath struct {
	Days           int        `json:"days"`
	LinesAdded     int        `json:"lines_added"`
	Killed7d       int        `json:"killed_7d"`
	Killed         int        `json:"killed"`
	FollowUpFix    bool       `json:"follow_up_fix"`
	WindowComplete bool       `json:"window_complete"`
	ReworkedBy     []Reworker `json:"reworked_by"`
}

// Reworker is a later commit that rewrote lines of the one measured.
type Reworker struct {
	SHA       string `json:"sha"`
	Subject   string `json:"subject"`
	Kind      string `json:"kind"`
	Revert    bool   `json:"revert"`
	DaysAfter int    `json:"days_after"`
	Killed    int    `json:"killed"`
}
