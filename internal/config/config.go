// Package config reads the file that names the sections the inbox shows.
//
// The three built-in buckets answer one question well, and a queue is personal:
// which work is mine, which org's is worth watching, what a bot opened. So a
// section is a gh search query with a name, in the order they want doing, which
// is the shape gh-dash proved and the reason it is hard to leave.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/kyleking/second-look/internal/plan"
)

// Reasons a config is refused. A file that exists and says something wrong is
// worth stopping for: the alternative is a queue quietly showing the built-in
// buckets while the file it was written into is ignored.
var (
	ErrNoName     = errors.New("a section needs a name")
	ErrNoQuery    = errors.New("a section needs a query")
	ErrUnknownKey = errors.New("the file carries a key the schema does not know")
	ErrNoCommand  = errors.New("a check needs a command")
	ErrNoFormat   = errors.New("a check needs a format: ast-grep, ruff, or text")
	ErrNoExts     = errors.New("a server needs the extensions it answers for")
	ErrNoAgent    = errors.New("an agent needs the command that starts it")
	ErrTwoPlans   = errors.New("a repository has one set of plan rules")
)

// Section is one query the inbox runs, under the name it is shown by.
type Section struct {
	Name  string `toml:"name"`
	Query string `toml:"query"`
}

// Check is one checker run over the files under review, beyond whatever the
// repository's own CI runs. A house rule about comment length and a ruff
// selector the project has not adopted are the same thing here: a command, and
// the shape it prints in.
type Check struct {
	Name string `toml:"name"`
	// Command is argv. A {files} argument is replaced by the paths under
	// review; a command without one is run as written and its answers are
	// filtered against the diff.
	Command []string `toml:"command"`
	// Format is ast-grep, ruff, or text, the last being path:line:col: message.
	Format string `toml:"format"`
	// Roots are the files marking the project the check is run in, in the order
	// they are believed. Unset, it runs once at the checkout, which in a
	// monorepo applies one package's settings to every package.
	Roots []string `toml:"roots,omitempty"`
	// Bin are directories under a project root holding the project's own copy
	// of the tool, searched before the PATH.
	Bin []string `toml:"bin,omitempty"`
}

// Agent is an agent the review can talk to over ACP. Command is the argv that
// starts its adapter — `devin acp` for Devin itself, or the shim an agent
// without a native server speaks through.
type Agent struct {
	Name    string   `toml:"name"`
	Command []string `toml:"command"`
	// Draft is what the pane's hand-off key sends this agent over a review
	// with nothing staged and no session yet, in place of second-look's own
	// default instruction — for naming a private skill (a slash command, a
	// house convention) the agent already knows rather than pointing it at
	// `second-look skill`.
	Draft string `toml:"draft,omitempty"`
	// Mode is the session mode to ask for once the session is up: `bypass`
	// for devin, `bypassPermissions` for claude-code-acp, whatever the
	// adapter calls it. A mode the session does not advertise is named on
	// the transcript, not applied.
	Mode string `toml:"mode,omitempty"`
}

// Server is a language server for extensions the built-in list does not cover,
// or a replacement for one it does. An extension named here wins, which is what
// makes this an override rather than an addition.
type Server struct {
	Name       string   `toml:"name"`
	Command    []string `toml:"command"`
	Extensions []string `toml:"extensions"`
	// Language is the languageId to send per extension, for a server that
	// serves more than one. A server that serves one needs none.
	Language map[string]string `toml:"language,omitempty"`
	// Roots are the files marking the project the server is started in, in the
	// order they are believed: each is looked for from the file up to the
	// checkout before the next is tried, so a workspace marker named first wins
	// over a package marker nearer the file. Unset, the server is started at
	// the checkout.
	Roots []string `toml:"roots,omitempty"`
	// Needs are paths, relative to a candidate root, without which the server
	// cannot run there. A directory holding a marker and none of these is
	// walked past rather than started in.
	Needs []string `toml:"needs,omitempty"`
	// Settings is what the server is configured with, in the shape that server
	// documents.
	Settings map[string]any `toml:"settings,omitempty"`
}

// Config is the whole file.
type Config struct {
	// Limit is how many pull requests each section asks for. A queue longer
	// than this is not a queue, and the search costs the same either way.
	Limit int `toml:"limit,omitempty"`
	// Priority are the label names that put a pull request waiting on your
	// review first. Unset, the built-in short list applies.
	Priority []string `toml:"priority,omitempty"`
	// WorkOrgs are the organizations whose pull requests count as work for
	// the queue's w toggle; every other owner reads as personal.
	WorkOrgs []string `toml:"work_orgs,omitempty"`
	// Sections replace the built-in buckets outright when the file names any.
	// Merging the two would put rows in front of you that no query asked for.
	Sections []Section `toml:"section"`
	// Generated names files this repository writes by machine, added to the
	// built-in patterns rather than replacing them: a monorepo's own generated
	// tree does not stop a lockfile being one. A trailing slash means a
	// directory anywhere in the path; anything else is a path or name suffix.
	Generated []string `toml:"generated,omitempty"`
	// Prefetch is how many reviews ahead of the cursor the queue stages in the
	// background. Nil is the built-in default and zero turns it off, which is
	// the difference the pointer is for: a queue nobody works through would
	// otherwise spend an afternoon of API reads on rows nobody opened.
	Prefetch *int `toml:"prefetch,omitempty"`
	// Dispatch is the command T runs to hand the todo set to an agent, with the
	// file holding the set as its last argument. Unset, T writes the file and
	// names it, which is the safe default: running an agent is not something to
	// start on a keystroke nobody configured.
	Dispatch []string `toml:"dispatch,omitempty"`
	// Icons is the glyph set drawn beside files and states: "auto" or unset
	// (the default: Nerd icons in a terminal that bundles them, such as
	// WezTerm, kitty, or Ghostty, and unicode elsewhere), "unicode" (or
	// "plain"), "nerd", or "none". ARAGONITE_ICONS overrides it.
	Icons string `toml:"icons,omitempty"`
	// Resume is the command T runs instead once the review carries an agent
	// session, with {session} replaced by it. Unset, every T starts a fresh
	// one, which is what a tool with no resumable session gets.
	//
	// The id is recorded by the agent itself through `second-look session`, so
	// nothing here has to know how a tool prints one.
	Resume []string `toml:"resume,omitempty"`
	// Agents are the agent tools the review can hand a session to over ACP, in
	// the order they are preferred: the first is the default, and
	// SECOND_LOOK_AGENT names another at startup. Dispatch, Resume, and
	// ListAgents stay the fallback for a tool with no adapter.
	Agents []Agent `toml:"agent,omitempty"`
	// ListAgents is the command that lists an agent tool's live sessions, in
	// argv. Its stdout is a JSON array in the shape `claude agents --json`
	// prints: objects carrying sessionId, which is the id a review records,
	// and state, which the screen repeats rather than interprets. Unset,
	// nothing probes and a session's state stays invisible, which is what a
	// tool with no listing gets.
	ListAgents []string `toml:"agents,omitempty"`
	// Checks are run over the review's files alongside the language server, and
	// their findings are listed with its. Unset, the review shows what the
	// language server says and nothing else: running a command on a keystroke
	// nobody configured is not something to do by default.
	Checks []Check `toml:"check,omitempty"`
	// Servers add languages to the built-in server list, or replace an entry in
	// it for an extension.
	Servers []Server `toml:"server,omitempty"`
	// Plans are the reading rules each repository keeps: what folds, what
	// never does, what reads after what, and what reads in which mode.
	Plans []plan.Rules `toml:"plan,omitempty"`
	// Coach is where the review draws its next step and its tips: "inline"
	// (the default) in the footer's status slot, or "band" as a labeled band
	// above the footer naming each step, why, and its key. The palette's :next
	// switches it for one review.
	Coach string `toml:"coach,omitempty"`
	// Vim turns the vim layer of the screen's text fields on or off. Nil is
	// the default, on: a field opens in insert mode, so typing works as it
	// always has, and esc steps to normal mode before a second one leaves.
	// False keeps enter, ctrl+j, and esc, with esc leaving at once.
	Vim *bool `toml:"vim,omitempty"`
}

// VimFields reports whether text fields take vim's keys, which they do unless
// the file turns them off.
func (c *Config) VimFields() bool {
	return c.Vim == nil || *c.Vim
}

// PriorityLabels is the labels that put a row first.
func (c *Config) PriorityLabels() []string {
	if len(c.Priority) == 0 {
		return []string{"priority", "urgent", "hotfix"}
	}

	return c.Priority
}

// IsWork reports whether an owner names one of the work organizations, which
// is what the queue's work-or-personal toggle reads. An empty list answers
// false for everything: nothing configured, nothing filtered.
func (c *Config) IsWork(owner string) bool {
	for _, org := range c.WorkOrgs {
		if strings.EqualFold(org, owner) {
			return true
		}
	}

	return false
}

// Path is where the config lives.
//
// It follows XDG rather than os.UserConfigDir, which on macOS answers
// ~/Library/Application Support: a file a person writes by hand and keeps in
// their dotfiles belongs beside gh's and gh-dash's, and the state second-look
// writes for itself is what belongs in the platform's own directory.
func Path() (string, error) {
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "second-look", "config.toml"), nil
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("finding your home directory: %w", err)
	}

	return filepath.Join(home, ".config", "second-look", "config.toml"), nil
}

// Load reads the config. A missing file is the empty config rather than an
// error: the built-in buckets are what most people want and nobody should have
// to write a file to get them.
func Load(path string) (*Config, error) {
	raw, err := os.ReadFile(path) //nolint:gosec // the path is the caller's own config location
	if os.IsNotExist(err) {
		return &Config{}, nil
	}

	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}

	var c Config

	s := string(raw)
	dec := toml.NewDecoder(strings.NewReader(s))
	dec.DisallowUnknownFields()

	if err := dec.Decode(&c); err != nil {
		if strict, ok := errors.AsType[*toml.StrictMissingError](err); ok {
			hint := ""
			if strings.Contains(s, "[[") {
				hint = " (a top-level key belongs above the first [[table]] header; below one it belongs to that table)"
			}

			return nil, fmt.Errorf("%s: %w%s\n%s", path, ErrUnknownKey, hint, strict.String())
		}

		return nil, fmt.Errorf("reading %s: %w", path, err)
	}

	if err := c.validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}

	return &c, nil
}

func (c *Config) validate() error {
	for i := range c.Sections {
		s := &c.Sections[i]

		if strings.TrimSpace(s.Name) == "" {
			return fmt.Errorf("section %d: %w", i+1, ErrNoName)
		}

		if strings.TrimSpace(s.Query) == "" {
			return fmt.Errorf("section %q: %w", s.Name, ErrNoQuery)
		}
	}

	for i := range c.Checks {
		if err := c.Checks[i].validate(i); err != nil {
			return err
		}
	}

	for i := range c.Agents {
		a := &c.Agents[i]

		if strings.TrimSpace(a.Name) == "" {
			return fmt.Errorf("agent %d: %w", i+1, ErrNoName)
		}

		if len(a.Command) == 0 {
			return fmt.Errorf("agent %q: %w", a.Name, ErrNoAgent)
		}
	}

	for i := range c.Servers {
		if err := c.Servers[i].validate(i); err != nil {
			return err
		}
	}

	return c.validatePlans()
}

func (c *Config) validatePlans() error {
	seen := map[string]bool{}

	for i := range c.Plans {
		if err := c.Plans[i].Validate(); err != nil {
			return fmt.Errorf("plan %d: %w", i+1, err)
		}

		repo := strings.ToLower(c.Plans[i].Repo)
		if seen[repo] {
			return fmt.Errorf("plan %q: %w", c.Plans[i].Repo, ErrTwoPlans)
		}

		seen[repo] = true
	}

	return nil
}

// PlanRules are the rules kept for a repository, named owner/name. A
// repository with none gets the empty set.
func (c *Config) PlanRules(repo string) plan.Rules {
	for _, r := range c.Plans {
		if strings.EqualFold(r.Repo, repo) {
			return r
		}
	}

	return plan.Rules{}
}

func (c *Check) validate(i int) error {
	if strings.TrimSpace(c.Name) == "" {
		return fmt.Errorf("check %d: %w", i+1, ErrNoName)
	}

	if len(c.Command) == 0 {
		return fmt.Errorf("check %q: %w", c.Name, ErrNoCommand)
	}

	switch c.Format {
	case "ast-grep", "ruff", "text", "":
		return nil
	}

	return fmt.Errorf("check %q: %w", c.Name, ErrNoFormat)
}

func (s *Server) validate(i int) error {
	if strings.TrimSpace(s.Name) == "" {
		return fmt.Errorf("server %d: %w", i+1, ErrNoName)
	}

	if len(s.Command) == 0 {
		return fmt.Errorf("server %q: %w", s.Name, ErrNoCommand)
	}

	if len(s.Extensions) == 0 {
		return fmt.Errorf("server %q: %w", s.Name, ErrNoExts)
	}

	return nil
}

// Picked is the agent name asks for, or the first listed when the ask is
// empty. A name nothing matches answers nil, which the caller reports rather
// than silently picking one.
func (c *Config) Picked(name string) *Agent {
	if name == "" && len(c.Agents) > 0 {
		return &c.Agents[0]
	}

	for i := range c.Agents {
		if c.Agents[i].Name == name {
			return &c.Agents[i]
		}
	}

	return nil
}
