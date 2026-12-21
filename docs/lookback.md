# Lookback: what did my agents merge this week?

Status: proposal. "Lookback" is a working name.

## The problem

Agents open and merge more than I can read one pull request at a time. From Dec 13 to 20, 1,313 pull requests merged across irm, hq, and account-manager. From Dec 17 00:00Z to Dec 18 14:03Z, 321 pull requests merged across irm, hq, and account-manager from me or the HQ bot, and at least 27 of them needed a revert, a repair, or a second pull request within a day. Reading those as 321 diffs is not possible, and reading none of them is how a blank Issues tab reached prod.

I want to open it whenever I have time, read everything merged since my last review in at most an hour (a day's worth when throughput is high), and come out knowing:

- what changed, grouped by the work it served, with the net code each group left behind
- how each group fits the work before and after it, and what broke afterwards
- what the deployed app looks like now on the screens a group touched
- where the time went, in a form a coding agent can read and turn into changes to skills and tools

The pieces exist, spread over several tools and skills that each answer part of it.

| Tool or skill | What it already answers |
| --- | --- |
| second-look | reads code with a reading plan, language server, agent pane, and images |
| slop-strata | aftermath of a merge: lines killed, follow-up fixes, reverts, oscillation |
| taime-keeper | goals, sessions, estimates against actual time, PR links |
| detest | whether a fix's test proves it |
| change-digest skill | groups PRs by premise and goal into a page, by hand each week |
| decision-retro skill | why a decision was reversed, from PRs and transcripts |
| verify-session skill | exports the requests from a transcript |
| HQ | deploys, Sentry, Linear, post-deploy verdicts for Coverbase repos |

Each weekly digest so far was built by an agent from scratch, so nothing carried over and every number was gathered again. Lookback makes the gathering deterministic and cached, keeps the agent's part to grouping and judging, and puts the reading in second-look.

## Decisions so far

- Reading happens in second-look's TUI, and anything that needs a protocol (images, agent, language server) uses the one second-look already speaks
- Collecting and caching live in second-look, with knobs for time window, contributor, and repository
- A group shows its net diff, not its PRs in sequence. Small fix and nit PRs fold into the change they repair, as long as the screen says which PRs are in a group and why
- Sessions come from tk links first and local transcripts second. tk will always be incomplete, so the transcript pipeline has to stand on its own and be cheap to rerun
- HQ's own analysis of itself is a separate, cloud version of this, built after this one shows what works
- Coverbase and personal repositories are both in scope, so escapes need a model that works with or without HQ
- tk owns the session index, and Lookback reads it. A second index here would be a second writer to one fact
- The net diff needs a checkout. Lookback picks one through tk's checkout leases and gh-repo-dashboard's clone scan, and never clones
- No hand-kept mapping of routes, screens, or repositories. Facts like which page a change touched come from what the code and HQ have learned (HQ's preview bindings), read through the HQ MCP when it answers and from a local cache when it does not
- Grouping is tools first and iterative: shared files, tickets, scopes, and branch names, refined over several cheap passes within the GitHub rate budget. A model sees only what those passes leave unplaced
- Grouping gets easier upstream, so PR titles, descriptions, and commit messages carry the keys it reads (ticket, follows or fixes, premise)
- Others should be able to run it, so nothing assumes my org, logins, or paths beyond config defaults

second-look does not call a model and does not run a daemon (DESIGN.md), and Lookback keeps both rules. The agent writes groups and summaries through CLI verbs, the same way it stages comments and plan stops today.

## How it fits together

```mermaid
flowchart LR
    C["collect<br/>(deterministic, cached)"] --> L[("ledger")]
    L --> A["agent<br/>group, summarize"]
    A --> L
    L --> T["TUI<br/>groups, net diff, screens"]
    L --> E["export<br/>for a coding agent"]
    T -->|ask| A
```

### The ledger

HQ already answers part of this for Coverbase repos: `file_outcomes` gives, for files, the merged PRs that touched them, the later PRs that reworked those lines, how much survived, escapes, and deploys, and `deploys` says which deploy carried a PR. DEV-13143 proposes an HQ tool that lists merged PRs with their groups. second-look has no MCP client yet, so phase 1 runs on GraphQL, git, and slop-strata alone, and HQ comes in a later phase. HQ then owns groups for Coverbase repositories and local grouping is the fallback. When the HQ MCP answers, collect reads these instead of recomputing them, and the ledger records which source each fact came from. When it does not, slop-strata and git answer the same questions more slowly.

One file per window under the user cache directory, beside the review store. Collect writes the facts, and the agent writes only the `groups` and `summary` fields, each tagged with who placed it. Everything below `prs` is keyed by merge SHA, which never changes, so a second run over an overlapping week fetches only the new merges.

```text
ledger
  window: since, until, authors[], repos[]
  prs[]: repo, number, title, author, merge_sha, merged_at, base, labels, linked tickets,
         review rounds, CI result, deploy times per environment, aftermath (from slop-strata),
         sessions[] (with how each was matched)
  escapes[]: what broke, found_by, found_at, the PR it points at, evidence link
  groups[]: premise, goal, category, prs[], placed_by (rule | agent | me), reason
  sessions[]: id, source, started, ended, active and wait time, summary path
```

The knobs are flags on `collect`: `--since`, `--until`, `--author` (repeatable, bots included), `--repo`, `--path` glob, and `--label`. `--since` defaults to the last review I marked done, so each sitting starts where the previous one stopped, and the other defaults are me and the HQ bot (about 850 PRs from Dec 13 to 20), and the repositories gh-repo-dashboard finds, never a list kept in config. Repositories that land on main without PRs, like mine, get a commit mode: the ledger holds commits keyed by SHA, grouped by trailers and scope.

### Grouping

Grouping runs cheapest first, the same layering the reading plan uses:

1. Keys the PRs carry: a ticket, a stack, "fixes #N" or "follows #N", a revert of a PR in the window, and the trailers PR descriptions will carry once ai-gh-pr writes them
2. Shared files within a few days, ignoring lockfiles, generated files, and hot files. A hot file is one a large share of the window's PRs touched, found from the window itself and never listed by hand, the same rule HQ uses when a file reaches more than half the routes. Without it, file overlap joined 584 of irm's 656 PRs from Dec 13 to 20 into one group through `dashboard/openapi.json` (103 PRs) and `dashboard/messages/en.json` (94), and hq's `ROADMAP.md` (95) did the same
   Ticket links gave the cleanest groups that week but covered only 18% of hq PRs and 32% of irm's, the conventional-commit scope chained a whole product area (96 irm PRs under `radar`), and the branch prefix is the author's login. So each signal is a pass over what the earlier ones left, never a grouping on its own
3. Aftermath: a PR whose lines a later PR in the window rewrote joins that later PR's group, so a fix and the change it repairs read as one
4. The agent, through `lookback group` verbs, names only the groups no key named and places whatever the first three left over. Category comes from the conventional-commit type and a ticket group's name from the ticket title, so neither needs a model

Each pass is cached with its inputs, so a rerun after new merges repeats only the passes whose inputs moved, and the agent is asked about the leftovers and the names, never the whole week.

A category (feature, fix, infra, tooling, HQ-on-HQ) sits on each group, so the first screen is a short list of groups by category with a strip across the week, not 300 rows in merge order.

An hour does not stretch over 130 groups, so a triage tier caps what is listed to read at about 20: groups with an escape, auth or secrets changes, UI with no screen, or an approval with no proof. The rest recede. The 27 rework PRs and 51 pair members the Dec 17 to 18 critique found by hand are the test fixture for grouping and aftermath.

### Net diff across a group

A group's diff runs from the parent of its first merge to its last merge, kept to the files the group touched. Another person's commit can land in between on one of those files, and that commit would then show up as part of the group. Before drawing, collect lists every first-parent commit in the range that touched a group file and is not in the group. If there are none, the net diff is exact. If there are some, each hunk is blamed at the last merge, and lines from outside the group draw with a marker naming the commit and author, so they are visible and never mistaken for the group's work. `p` on a hunk lists the PRs whose lines it holds, and the per-PR diffs stay one key away for when the process matters.

### Context before and after

For each group the screen lists the earlier work on the same files and symbols over 90 days (slop-strata's lineage and oscillation already find this), the ticket or project it served, and the aftermath of its own lines through the end of the window. A function that flipped three times this month says more about the process than any one diff.

### Escapes

An escape is a later change, ticket, or alert that points at a merged PR as the cause. Each source is an adapter that yields the same record, so a personal repo with no observability still gets the first two:

| Source | Works where | Signal |
| --- | --- | --- |
| git | everywhere | revert, follow-up fix, lines killed within 7 days (slop-strata) |
| GitHub issues | everywhere | a bug issue closed by a commit that blames into a PR |
| Linear | Coverbase | bug tickets linked to a PR, or opened after its deploy |
| Sentry | Coverbase | an issue first seen in a release that contains the PR |
| HQ | Coverbase, optional | post-deploy verdicts, triage, alarm links |

Each escape records who found it (me, a customer, an alarm, a bot) because "found by a customer" is the number worth driving down.

### Screens from the deployed app

second-look already draws images in kitty, iTerm2, and sixel terminals. HQ already learns which preview pages a change reaches from the code and from past reviews (hq#4850 replaced the declared list), so Lookback asks HQ for a group's pages instead of keeping its own list. Capturing shells out, the same way `[[check]]` does, to a browser command, and web-look already carries the browser setup. Captures are cached by deploy SHA and page, so the screen shows what is live now beside any screenshot the PR body carried at merge time. A repository HQ does not cover gets no screens rather than a hand-written list.

### Sessions

tk owns this. It already records a goal's session ids and PR links, and it gains a transcript index for the sessions that never reported to it. Matching records which rule matched:

1. tk: a goal's session ids and its PR links
2. Transcripts: a PR URL, the head branch, or a commit SHA in a session's tool output under `~/.claude/projects`, indexed once by file size and modification time so a rerun reads only new or grown files

The transcripts here total 17 GB, so nothing reads them whole on demand. A first deterministic pass pulls user messages and question answers (the verify-session exporter), tool calls with counts, failures and retries, durations, and PRs touched, into a small record per session. An agent pass then writes a summary through a tk verb, cached by the transcript's hash, so it runs once per session. Lookback reads those records and never parses a transcript itself.

### Descriptions that carry the keys

The cheapest grouping signal is one the author writes down. ai-gh-pr will add a fixed block under the `AI Summary:` line, which keeps its one-heading rule and lets a parser read it:

```text
group: DEV-13149 question-loop        (ticket, or a short slug when there is none)
premise: one sentence                  goal: one sentence
relates: fixes #5590, follows #5530   (follows, fixes, reverts, stacked-on, supersedes)
proof: seen-running | tests-only | unverified    deploy-check: what to look at after deploy
```

`relates` turns rework detection from a guess over shared files into a lookup, and `proof` replaces the free-text "unverified" that 184 of 321 descriptions carried on Dec 17 and 18. Commits made by agents carry `relates` as git trailers, so a squash keeps them.

### Export for a coding agent

`lookback export` writes a markdown index and the ledger JSON for one window: each group's timeline (first commit, PR opened, review rounds, merge, deploy, escapes), active against wait time from tk, its rework chain, and the paths to its session summaries. The decision-retro skill reads this instead of gathering again, and its proposed edits to skills and docs are the output of the week.

## Phases

Each phase is usable on its own.

1. `collect` and the ledger, with the knobs, the cache by merge SHA, and slop-strata aftermath. Text output and `--json`. This alone replaces the gathering step of change-digest
   - Shipped: commit mode (`second-look lookback collect`), which reads the first-parent commits of each repository's default branch from local git, keyed by SHA. Escapes come from reverts, fixes that quote a SHA, fixes in the same conventional-commit scope within seven days, and slop-strata's `reworked_by`. Aftermath is cached by SHA when its window is complete
   - Left: escapes on personal repositories narrow to a later fix commit, revert, or closed issue that touches the change's lines, because counting any rewrite made slop-strata 171 of 239 escapes. The window starts at the last review marked done
   - Left: pull request mode over GraphQL. It fills the same ledger with entries keyed by merge SHA, and adds `--label`, `--path`, and the PR-only fields (review rounds, CI, deploys)
2. Grouping layers 1 to 3, the `group` verbs, and the TUI group list opening the existing review screen on a net diff with PR attribution
3. Escape adapters: git and GitHub issues first, then Linear and Sentry
4. Sessions, built in tk: the transcript index, the deterministic pass, and cached summaries, which Lookback then reads
5. Screens: pages from HQ's preview bindings, cached locally, and the capture command
6. Export, and decision-retro rewritten to read it. The HQ cloud version starts from what phases 1 to 6 proved

## Open questions

- Whether the hosted review lives in yak-shears or beside it. A hosted second-look needs auth, a store of staged reviews, and the same verbs the CLI has
- Which ai-gh-pr trailers carry the grouping keys, and whether commit messages carry them too
