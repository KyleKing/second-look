package main

const shortHelp = `second-look — prepare a code review locally, then post it in one call.

  <pr> is 42 for this checkout's repository, or owner/repo#42, or a PR URL.

  second-look get <pr>             fetch the PR, prepare the review, check it out
  second-look comment add <pr>     stage comments from a JSON batch on stdin
  second-look plan <verb> <pr>     stage the reading plan: claim, stop, chapter, mode, ask
  second-look show <pr>            print the prepared review
  second-look show <pr> --diff     print the diff with every comment marked on it
  second-look show <pr> --payload  print exactly what would be sent
  second-look show <pr> --threads  print the review threads and their ids
  second-look context <pr> <id>    one comment with its hunk, note, and thread
  second-look todo <pr>            every comment an agent still owes work on
  second-look post <pr>            post the review
  second-look post <pr> --dry-run  print the request without sending it
  second-look post <pr> --only <id>  post one comment on its own, now
  second-look post <pr> --fixes <to>  hand todo replies to local or nobody
  second-look local [--branch|--base <ref>]  review this checkout's own diff
  second-look local --range A..B | -r <revset>  review a git range or a jj revset
  second-look inbox                the review queue, in your own sections
  second-look threads              conversations that moved since you looked
  second-look reviews              what is staged locally, in the store
  second-look gc                   drop reviews for merged or closed PRs, sweep caches
  second-look retro [<pr>]         what was staged against what posted, and what came of it
  second-look lookback collect     what landed on main in a window, and what came of it
  second-look later                the comments set aside for after reviewing
  second-look status               one line of what the queue holds, for a prompt
  second-look journal              read the usage journal back: keys, waits, sittings
  second-look keys                 which keys you use, never use, or press for nothing
  second-look session <pr> <id>    record the agent session working this review
  second-look skill                print the agent instructions this binary carries

  --help  the full contract, including every JSON field
`

// longHelp is written for an agent with no other documentation. It states the
// fields, which of them post, and what is refused, because a tool an agent drives
// blind has to answer those three questions itself.
const longHelp = `second-look — prepare a code review locally, then post it in one call.

The prepared review lives at .second-look/pr-<number>.toml. TOML because a person
edits it; JSON at both edges because an agent writes it and gh posts it.

Every field is either posted or local. Local fields are shown while reviewing and
never sent. The split is enforced by the payload builder, which reads only the
posted fields, so a local field cannot leak by being forgotten.

COMMANDS

NAMING A PULL REQUEST

  Every command below takes <pr> in three shapes. 42 is this checkout's own
  repository. owner/repo#42 and a pull request URL name any other, which is what
  makes reviewing one you have no clone of possible.

  A review of a repository this directory is not a checkout of keeps its state
  under the user config directory instead of in a working copy, one directory per
  repository, and second-look reviews lists both.

  second-look <pr>
      Open the review screen: the diff with the prepared review's comments
      inline, where they anchor. m then r, d, or x marks a comment ready,
      draft, or skipped, i writes one where it sits, and P publishes the review.
      Press ? for every key.

      It needs no checkout. The diff, the open threads, and the comment id a
      reply carries all come off the API, so a pull request is read, triaged,
      answered, and posted with no working copy at all. What a tree adds is
      reading around the change and running it, which is what C and ! are for.

      C claims the best clone of the repository on this laptop and moves it
      onto the pull request, asking before it stashes anything, then draws the
      screen again. Cloning is never done for you: a repository with no clone
      here is reviewed from the API, and C says so. The claim is a lease the
      session holds, so a second second-look does not move the tree out from
      under this one; it is handed back when the review closes.

      Moving is a grammar rather than a key per destination: ] or [ followed by
      h, f, c, t, or u goes to the next or previous hunk, file, comment, thread,
      or unread hunk, n repeats that motion and N reverses it, and . repeats the
      last change. So triaging a review reads "]c" then "n . n . n .", and
      reading one through reads "]u" then "n" until nothing answers.

      ]r and [r compare against the next newer or older round the review was
      read at, the way H then a digit does, and leave the cursor on its file and
      line. The whole diff is the oldest stop. Where the round hides that line,
      the cursor lands on the nearest one still drawn and the status says so.

      P then a, r, or c submits the review: approving, requesting changes, or
      commenting. The second key both confirms the post and says what kind of
      review it is, and what it says is written back, so a review posted as an
      approval does not read afterwards as a comment. There is no key for
      sending it as whatever the file already says, because that is the decision
      the confirmation exists to take. o opens the pull request in a browser,
      which is where to go the moment it posts.

      M squash-merges the pull request and deletes its head branch, M again to
      confirm. It refuses while anything is still staged, since a review left
      behind by a merge is work nobody will post.

      l picks labels for the pull request from the repository's own, which are
      read once a day, and enter adds or removes the one under the cursor. In
      the queue it does the same for the row. While writing, ctrl+n completes an
      @ from the people on the pull request, then from whoever has commented on
      or reviewed the repository's recent ones, bots among them.

      P then p posts the comment under the cursor on its own and takes it off
      the review. Everything that leaves the machine sits under P and nothing
      goes on one key: P names what would go out, and the second key sends it.
      A todo reply asks who gets the fix first, as the event keys do.

      w hides hunks that change nothing but whitespace and says how many it
      hid, and takes them out of the read count too, since a hunk nobody is
      being asked to read should not hold the count short of its total. A
      re-indent, a tabs-to-spaces pass, and a trailing-whitespace strip all
      count as whitespace; a line that gained a character does not.

      W hides more: every hunk a parser says changed no code, which adds a
      re-wrap across line boundaries and a comment nobody has to re-read. The
      grammars come from ast-grep, so W says so where that is not installed and
      w keeps working either way.

      Files are grouped by the directory they sit in, which in a Go tree is one
      package, with the file and hunk counts on each heading so a directory can
      be taken or left as a unit. ]d walks the groups.

      \\ walks three views: both, the code, the comments. Both is the diff with
      what is being said about it inline. The code is the file as it reads after
      the change, with a removal standing as one line saying how much came out
      and each conversation standing as one row naming what it is, which za
      opens. The comments are what will post, grouped by file with the counts on
      each heading and skipped ones counted rather than listed. It is the same
      rows in all three, so every key works in each, and the cursor keeps its
      comment across the change.

      / searches, and tab inside the prompt restricts the search to hunks not
      yet read, which is the question a second pass asks and no other reviewer
      answers. A committed pattern becomes the motion n repeats, so a search and
      a jump between hunks are walked with the same key.

      space marks the hunk under the cursor read, or the whole file from a file
      line. What is read is kept in .second-look/seen/ against the hunk's
      content rather than its position, so a force-push that does not touch a
      hunk leaves it read.

      i writes a new comment on the line, and
      i on an open thread writes the answer to it. e edits what is already
      there: a staged comment, and the review's own body and note, which are
      rows the cursor lands on. Both open an editor in the frame, over the
      block being written, so the line being answered stays on screen: enter
      saves, ctrl+j or alt+enter starts a new line, and ctrl+e hands it to
      $EDITOR for the edits a text box is the wrong shape for. The editor is a
      vim field: it opens in insert mode, esc goes to normal mode, and a second
      esc leaves with what is typed kept. vim = false in the config makes one
      esc leave. Saving stages a draft; nothing is sent until P.

      \ opens the page of what is shown: \t the threads, \c the comments,
      \g \s \w \i the grammar, side by side, wrap, and images, \p the next
      preset of those, and \\ the next view. bb opens the checkout's branches
      and CI, and bd deletes the branch after a confirm. gi is the card about
      the pull request, Y yanks path:line, and ctrl+l restages.

      z folds what the cursor is on: a chapter from its heading, a whole file
      from its name, one hunk from anywhere inside it, and a comment's note from
      the comment. A closed fold shows ▸ and hides everything under it, and an
      open one shows ▾. za inverts it, zR opens everything, and zM folds to the
      chapters, which is the outline a long review is read from. A note over two
      lines starts folded, since it carries the evidence for a comment rather
      than the comment.

      E edits a comment's local note, and ! hands the terminal to $SHELL in the
      repository and appends what the session printed to that note. Running the
      code under review and then writing the comment is the flow that exists
      for; the note never posts, so a transcript stays on this machine. It
      refuses while the checkout is on another branch or missing, since a shell
      there would run against something other than the diff.

      Conversations already open on the pull request are shown where they
      anchor, and i on one writes the answer in $EDITOR, staged as a reply.

      A asks the configured agent three questions about the diff that is
      already on screen: p orders the files into a reading path, c writes a
      decision card for the hunk under the cursor -- what it changes, what to
      verify, the one question to answer -- and d checks whether the diff does
      what its description claims. The answers draw where a line question's
      answer already goes and post nothing. A path answer is also the last
      motion, so n and N walk the files in the agent's order rather than the
      diff's. It runs the dispatch command with the question as its argument,
      so a review with none configured says so.

      Q asks for a checker and appends what it printed to the review's own
      note, which never posts: s runs slop-strata change over the pull
      request's head and merge base, c runs detest context over the changed
      paths where the checkout has a .detest/, and p runs detest prove. Prove
      runs the pull request's own tests in temporary worktrees, so it has its
      own key, is never repeated by the dot key, and nothing runs it when a
      review is opened, staged, or prefetched. A checker missing from the PATH
      or exiting non-zero is written into the note as that, with what it
      printed, and is never filed as a clean result. A review with no checkout
      has no Q.

      It creates the prepared review and caches the diff if they are missing,
      and moves the working copy only when C asks. A review staged against an
      older head is refused rather than shown beside a diff it was not written
      against.

  second-look
      The same, for the pull request the current branch belongs to. Which
      review a branch means is never guessed: a branch with no pull request
      behind it, and a directory that is no checkout at all, name nothing, so
      the queue opens on what is already staged instead. A pipe gets the error,
      since there is no screen to send it to.

  second-look local [--branch] [--base <ref>]
      The same screen over the checkout's own change rather than a pull
      request's. Bare, it reviews the working copy against HEAD -- on jj that
      is the working-copy change itself, so a file @ adds is in the diff
      without being staged. --branch reviews the branch against where it left
      its base, origin/HEAD in git and trunk() in jj, and --base names that
      base instead. --range A..B reviews a git range, the commits B has and A
      does not, and -r reviews the revisions a jj revset names, which must be
      contiguous with one head; each refuses the other backend. The header
      names the range and how many commits it spans. A pipe gets the patch and
      writes nothing.

      Comments written here are notes in .second-look/local.toml and go
      nowhere else: there is nothing to post to, so S says so rather than
      asking, and M, P, o, and C are the pull request's own keys with nothing
      to act on. F writes a different kind of note -- a [TODO: line into the
      source itself, indented like the line it guards, which is the one reader
      a marker exists for. Everything that reads the tree -- read marks, the
      language server, generated-file grouping, T -- works, because the
      checkout is already the thing under review. Restaging re-reads it, so
      the review follows the working copy as it is edited, markers included.

  second-look get <pr>
      Read the pull request, write the prepared review, and cache the diff under
      .second-look/diff/. Inside a checkout of the repository it also moves the
      working copy onto the pull request head. Run this first: every later
      command reads the head commit and the diff it leaves.

      It also caches the pull request's unresolved review threads under
      .second-look/threads/, which is what the review screen shows and answers.
      A resolved or outdated thread is skipped: an outdated one anchors to a
      line the diff no longer carries.

      It never clones, and it needs no checkout: a repository with no clone here
      has its review, diff, and threads written under the user config directory
      instead. A dirty working tree stops a move, and on a terminal it
      asks first: answer yes and the work is parked with git stash, which
      "git stash pop" brings back. A run nobody is watching is never asked and
      never moved. Already being on the pull request head is fine however dirty
      the tree, since refusing to review a branch you already have would be
      wrong.

  second-look comment add <pr>
      Read a JSON batch on stdin and stage it. A comment carrying an id that is
      already present replaces it; anything else is appended. The whole review is
      validated before anything is written, so a rejected batch changes nothing.

      Every comment it stages is held as a draft, whatever status it arrived
      with, and the run says how many it held. A comment written by something
      other than the author is a proposal about someone else's code, and post
      refuses while any draft remains, so the author rules on each one. A skip
      is left alone: it records a finding already considered and declined.

  second-look plan claim|stop|chapter|mode|ask <pr>
      Stage the reading plan the review screen reads the change in: what it
      claims, the stops a tour pauses at, chapter names, modes, and moves, and
      the questions asked of an agent with their answers. Each verb reads one
      JSON object on stdin, anchored to the cached diff like a comment, and
      writes the local [plan] table, which never posts. second-look plan alone
      prints every verb's shape.

  second-look show <pr>
      Print the prepared review as JSON, local fields included.

  second-look show <pr> --diff
      Print the cached diff with each staged comment marked, as a <<< line under
      the line it anchors to. Read this rather than opening the files: it is the
      change the review is about, at the commit the review was written against.

  second-look show <pr> --payload
      Print exactly what would be sent. Use this to confirm what stays local.

  second-look show <pr> --threads
      Print the pull request's unresolved review threads as second-look get last
      read them, each with the comment id a reply addresses. Put that id in a
      comment's in_reply_to to answer the thread.

  second-look context <pr> <comment-id>
      Print one comment with everything around it: where it anchors, its body,
      the note that never posts, the hunk it sits in with the anchored lines
      marked, and the conversation it answers. This is what to read before
      acting on a finding.

  second-look todo <pr>
      Print every comment whose status is todo, each with the context reading it
      needs. A todo means the author has handed the comment back for work. Answer
      one by staging it again with a turn appended, which holds it as a draft for
      the author to rule on. Posting refuses while any todo remains.

  second-look post <pr> [--dry-run]
      Post the review in one request, then post any replies. Refuses while any
      comment is still a draft. On success the prepared review is removed:
      GitHub is the source of truth from that point and re-running post would
      publish a second copy. A todo reply posts like any reply, and --fixes names
      who gets its fix afterwards (local or nobody, the default), the same
      choice S asks for on the screen.

  second-look post <pr> --only <id>
      Post one comment on its own, outside any review, for the finding worth
      saying now rather than at the end. The anchor guard runs first, the rest
      of the review stays staged, and the comment is taken out of the file
      because GitHub owns it from that moment. It takes --fixes for a todo reply.

  second-look inbox [--json]
      The review queue, as the sections your config names or six built-in lanes
      when it names none: ready to merge, back to you, in progress, to review,
      waiting on others, and merged. Each line carries the repository, the author,
      how stale it is, and the title, which is enough to triage without opening
      anything. A terminal gets the screen and a pipe or --json gets the text.

      The sections are independent searches, so they run at once and the screen
      draws each as it lands, with the headings saying which are still out. / on
      any of these screens narrows the rows to those carrying a word, matching
      the repository, the author, the title, and the line last said. esc puts
      them back and q leaves.

      This screen, the conversations, and the staged reviews are three tabs of
      one screen. Each command opens on its own tab, 1, 2, and 3 pick one, and
      ]q and [q step through them, as ]u and [u step through the rows that
      still need a look and n and N repeat either. Every tab keeps its own cursor and filter, and
      every tab starts when the screen opens, so each count is in the strip at
      once, dim while it is the last visit's. Reading a review comes back to
      the row it was opened from, or to the row that took its place where the
      review has since posted.

      Each bucket is ordered for triage rather than by recency. Drafts sink to
      the bottom. Above them come reviews you have commented in or read here, then a
      priority label, then a request where you are the only person asked, then
      one in the area of the pull request you opened last, and then the oldest.
      The line counts order nothing.

      The pipe and --json answer in that same order, and each row there carries
      reviewed, started, added, and removed: what this laptop already knows about it. So
      whatever works through a queue takes the ones already started first, and
      a row with no counts is one nobody has measured.

      enter reviews the pull request under the cursor, C moves a checkout onto
      it, i comments on the pull request itself in $EDITOR, P then a approves
      it (P a again to confirm), and o opens it on GitHub. Opening one needs no clone of
      its repository, which is the point: getting to a review costs an API read
      rather than a clone and a branch switch.

      Merging is not here. It is M in the review screen, where the diff has been
      read by the time the key is reachable.

      It reads GitHub and nothing local, so it works from anywhere gh is logged
      in rather than only inside a checkout. One bucket failing prints its
      reason and leaves the others: a rate limit on the merged list is no reason
      to stop showing what is waiting.

  second-look threads [--json]
      The conversations across your open pull requests that are yours to answer,
      in three buckets: what moved since you last looked, what is still waiting
      on you, then what is waiting on somebody else. A terminal gets the screen
      and a pipe or --json gets the text, so an agent and a person run the same
      command.

      A conversation is yours when the pull request is yours, when you have
      commented in it, or when a comment names you. Three surfaces count: inline
      review threads, the pull request's own comments, and the bodies submitted
      reviews carry.

      R marks a conversation dealt with, which always means a thumbs-up and,
      on a thread, the resolve as well. The reaction is the marker a person
      recognizes and the only one a pull request comment or a review body can
      carry, since GitHub gives neither a resolve. It goes on the comment that
      opened the conversation rather than on the last reply to it.

      So a resolved thread is gone from the queue, and so is anything you have
      already thumbs-upped.

      A machine account reaches the queue only through an inline review thread.
      That is the one surface where what a bot says is anchored to code and can
      be resolved; its pull request comments are status posts nobody ever
      resolves, so admitting them would fill the queue with rows that never
      leave.

      "New" means new to you, not new to GitHub. What you have read is kept
      per conversation in the user config directory rather than in a repository,
      because the queue spans repositories. enter reads a conversation and marks
      it; space marks one without opening it. Which bucket a row is in is fixed
      while the screen is open, so marking one read does not move it out from
      under the cursor.

      i stages a reply. The answer is written in the review screen, which is
      where a threaded reply already lives, so i leaves this screen and opens
      that one. Standing somewhere else is fine, whichever repository the
      conversation is on: the checkout moves onto the pull request on the way,
      asking before it stashes anything.

      A pull request in another repository is found by asking gh-repo-dashboard
      which clones of it are on this laptop ("gh repo-dashboard --cli", read
      from its cache, so no network). One answer is used and several are offered
      best first: already on the branch, then clean, then one that would need a
      stash. None, or a dashboard too old to answer, means the review opens from
      the API with its state under the user config directory.

  second-look reviews [--json]
      List the reviews staged under .second-look/ in this checkout, newest
      first. A terminal gets a screen where enter opens one, and a pipe or
      --json gets the text. Opening one you are not standing on moves the
      checkout onto it, asking before it stashes anything.

      Everything it prints is unfinished by definition: the artifact is deleted
      the moment a review posts. Each row says what the review holds and what
      state it is in -- blocked when a comment is still a draft, which stops the
      submit -- and a file that no longer parses is listed with the reason
      rather than skipped.

      A pull request based on another one staged here is a stack, and the chain
      is grouped with the bottom first, which is the order the diffs read in.
      The pipe and --json carry that order too, so whatever reviews them in turn
      reads the bottom of a stack before what sits on it.

  second-look gc [--dry-run] [--stale]
      Ask the forge about every staged review, drop the ones whose pull request
      merged or closed, then sweep every cache no staged review's head still
      points at. A review whose pull request is still open is kept, and so is
      one the forge would not answer for, since deleting work on a guess is how
      a cleanup turns destructive. --dry-run lists what would go and changes
      nothing. --stale also drops a review that holds nothing postable -- only
      drafts, skips, and no body -- and has sat untouched for a month, which is
      a draft abandoned rather than work in progress.

  second-look lookback collect [--since 7d] [--until now] [--author <name>]... [--repo owner/name]... [--json]
      List the first-parent commits that landed on each repository's default
      branch in the window, for repositories that commit to main without pull
      requests. --since and --until take a span back from now (12h, 7d, 2w) or
      a date (2026-12-13); the window is the last 7 days by default. --author
      matches a substring of git's "Name <email>" and repeats; by default it is
      your gh login, display name, and public email. --repo repeats and names
      repositories gh repo-dashboard scanned; by default it is every scanned
      repository owned by your login. Each commit carries its type and scope,
      files and lines changed, and, when slop-strata is on PATH, its aftermath
      (killed_7d, follow_up_fix, reworked_by). escapes lists the later commits
      that reverted or repaired a listed commit: git finds reverts, fixes that
      quote a SHA, and fixes in the same scope within 7 days, and slop-strata
      adds the rest. Aftermath is cached by SHA under the user cache directory,
      so a rerun analyzes only new commits. Without slop-strata the output says
      so in notes and carries only the git escapes. Reads local git only.

  second-look retro [<pr>] [--since 30d] [--json]
      Set what an agent staged against what you posted, for every review in the
      window (30 days by default, in h, d, or w), across repositories. Each
      comment comes back with staged_body, the posted body, and an outcome:
      unchanged, edited, skipped, later, added (written in the screen, so there
      was no staged body), or discarded (the review it sat in was thrown away
      unposted, by d in the reviews screen or by gc). It carries skip_reason,
      note, and turn, and for a comment that posted, the replies on its thread
      and whether the thread was resolved, which it reads from GitHub with one
      GraphQL query per pull request. A pull request GitHub will not answer for
      is marked unread and fails the run rather than passing as quiet.

      The records are written when a review posts and when one is discarded,
      under the user config directory, so the window reaches reviews staged in
      any checkout or none.

  second-look later [--json]
  second-look later done <id>
      List the comments set aside with J in the review screen, or remove one
      once it is dealt with. J marks a comment later: it never posts, never
      blocks a post, and survives the review it came from. The entry (pull
      request, path, line, anchor, body, note, date) is written to the list at
      once, in one file under the user config directory, and posting,
      discarding, and gc leave it alone. Setting the comment to any other state
      removes its entry. An agent cannot stage a later comment: a batch that
      says later is held as a draft, as ready is, for the author to rule on.

  second-look status
      Print one line of what the queues hold: unread conversations, staged
      reviews, and how many of them are blocked, ended with how old the queue
      read behind those numbers is. It asks GitHub nothing -- the counts are
      what the conversations tab wrote the last time it was open -- so it is
      cheap enough for a shell prompt or a new tab to run. A queue that has
      never been read says so rather than reporting an old count as live.

  second-look journal
      Read the usage journal back: the sittings it spans and how long they
      ran, every key counted per screen, what each chord leader was followed
      by, and the waits -- how long the head check held a frame and how long
      a review held the screen. Typed text is never in it, so the counts are
      about reaching, not writing. It is the evidence the parked decisions in
      ROADMAP.md are waiting on.

  second-look keys
      Read the usage log against the keymap: the keys never pressed, the ones
      pressed with nothing bound, and the keys that mean different things in
      different places. A key not pressed in 30 days is drawn bold and
      underlined in the footer and the legend.

  second-look session <pr> [<session-id> [tool]]
      Record the agent session this review is being worked in, or print the one
      already recorded. The agent writes its own id here: every tool says it
      differently and the process holding the id is the one that knows it for
      certain. Claude Code has it in CLAUDE_CODE_SESSION_ID.

      It is recorded on the review, so it goes when the review posts: a second
      round starts a session of its own rather than resuming one whose context
      is a diff that no longer exists. While it is there, T runs the resume
      command from the config instead of the dispatch one.

  second-look skill
      Print the instructions for an agent driving this binary, as a skill file
      ready to write to a skills directory. It says what this help does not:
      which commands an agent should never run, and how to use the local fields.
      Read it, or install it with

        second-look skill > ~/.claude/skills/second-look/SKILL.md

CONFIG

  ~/.config/second-look/config.toml, or $XDG_CONFIG_HOME/second-look/config.toml.
  It sits beside gh's and gh-dash's rather than in the platform's own config
  directory, because a person writes it by hand and keeps it in their dotfiles.
  Everything second-look writes for itself stays in the platform directory.

  Optional. Without it the inbox shows the six built-in lanes.

    limit = 25                        # rows per section, 30 by default
    priority = ["priority", "urgent"] # labels that lead "to review"
    work_orgs = ["acme"]              # owners w counts as work; the rest is personal

    [[section]]
    name = "needs my review"
    query = "review-requested:@me is:open archived:false sort:updated-desc"

    [[section]]
    name = "my work"
    query = "author:@me org:acme is:open archived:false sort:updated-desc"

  A query is gh search prs terms, which is what GitHub's own search box takes.
  A sort: qualifier becomes gh's --sort and --order, and a query naming no
  subject is scoped to what involves you, so a query written for gh-dash answers
  the same way here. Sections replace the built-in buckets outright: merging the
  two would put rows in front of you that no query asked for.

  prefetch = 3
      How many reviews to stage in the background ahead of the cursor. Zero
      turns it off. Staging one costs three reads, and the queue holds back
      while the hourly allowance is thin.

  dispatch = ["claude", "-p"]
      What T runs over the written-out todo set, with the file as its last
      argument. Unset, T writes the file and names it.

  resume = ["claude", "-p", "--resume", "{session}"]
      What T runs instead once the review carries an agent session, with
      {session} replaced by it. The agent records that id itself with
      second-look session, so nothing here has to know how a tool prints one.
      Unset, every T starts a fresh session.

  agents = ["claude", "agents", "--json"]
      What lists the agent's live sessions, printing a JSON array of objects
      carrying sessionId and state (or status). A review's recorded session
      found in it draws its state on the staged row, in the review's title,
      and in second-look status; a session absent from it ended. Unset,
      nothing probes.

  limit, prefetch, generated, dispatch, resume, and agents are top-level keys, so they
  belong above the first [[section]]: TOML reads a bare key after a table header
  as part of that table, where it is refused as a key the schema does not know.

  A file that exists and says something wrong is reported and the built-in
  buckets are used, so a typo leaves a working queue. An unknown key is refused
  for the same reason it is in a prepared review: a misspelled key does not do
  what its author meant.

BATCH SHAPE (stdin to second-look comment add)

  {
    "note":  "review-level private note, replaces the existing one",
    "body":  "review-level comment, posted",
    "event": "COMMENT | APPROVE | REQUEST_CHANGES",
    "comments": [
      {
        "id":       "stable across edits, yours to choose",
        "path":     "internal/vcs/diff.go",
        "line":     16,
        "side":     "RIGHT | LEFT",
        "start_line": 0,
        "start_side": "",
        "body":     "the exact text to post",
        "in_reply_to": 0,
        "note":     "why this comment exists: evidence, the command that proved it",
        "status":   "ready | draft | todo | skip, and ready (or later) is held as draft",
        "skip_reason": "required when status is skip",
        "turn":     [{"author": "who is speaking", "body": "what they said"}]
      }
    ]
  }

WHAT POSTS

  review:   body, event, head_sha (as commit_id)
  comment:  path, line, side, start_line, start_side, body
  reply:    body, to the comment named by in_reply_to

WHAT STAYS LOCAL

  review:   note
  comment:  id, anchor, note, staged_body, status, skip_reason, turn

  A skipped comment is never posted and stays in the file, so a finding that was
  considered and declined reads as considered rather than forgotten.

  A body carrying a suggestion fence posts as a GitHub suggestion. It has to
  hang from the RIGHT side and cover only lines the file that results has, and
  both are checked when the comment is staged rather than when it is posted.

  A body embeds a local screenshot or clip as ![alt](attach:path), a path with
  spaces as attach:<path>. png, jpg, gif, webp, mp4, and mov upload to
  user-attachments as the body posts and the posted text carries the URL. A
  path without ~ or a leading / sits under the review's root, and the same
  file named twice uploads once. A file that is missing, unreadable, or over
  the size cap refuses the post rather than shipping a broken link.

  The review screen previews images with \ then i, drawing them on the
  terminal itself where the terminal speaks kitty, iTerm2, or sixel graphics.

  Turns are the exchange about a comment, in the order it was said. They append
  rather than replace, so send only what is new and nothing already there is
  lost. The note is one mutating field and keeps no argument; the turns keep it.

WHAT IS REFUSED

  An unknown field, in the batch or in the file. A misspelled key is a hand-edit
  that will not do what its author meant, and a field the schema does not know is
  one the split cannot classify.

  A comment on a line the diff does not carry, start_line included. A line
  number invented out of nothing is the most common failure in this workflow,
  and GitHub refuses the comment anyway, so it is caught while staging rather
  than on the wire. A multi-line comment whose two ends fall in different
  hunks is refused for the same reason.

  A diff that carries a file more than once, which is a per-commit patch
  series rather than the pull request's diff. Its line numbers belong to an
  intermediate commit, so no anchor into it can be trusted.

  A comment whose diff line has changed since it was staged, and a post against
  a pull request that has new commits. Re-run second-look get and re-read them.

  A draft at post time. Mark it ready or skip it; second-look will not guess.

  A review with no body and no comments left to post, which is what skipping
  every comment leaves behind. An APPROVE says something on its own and is
  allowed to be empty; a COMMENT carrying nothing is a keystroke nobody meant.

  A comment with no path, no positive line, or a side that is not RIGHT or LEFT,
  unless it is a reply. Every problem is reported at once, not just the first.

ANCHORS

  line is in the file's post-image when side is RIGHT and its pre-image when LEFT,
  which is GitHub's own convention. For a multi-line comment, start_line and
  start_side mark the first line and line marks the last.

  Staging quotes the diff line an anchor points at into the comment's anchor
  field, and posting compares that text against the live diff byte for byte.
  The quote is second-look's, not yours: it is overwritten on every stage.
`
