package main_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/kyleking/aragonite/ghcassette"

	"github.com/kyleking/second-look/internal/artifact"
	"github.com/kyleking/second-look/internal/retro"
)

// retroThreads answers the threads query with a viewer who wrote two of the
// posted comments, one of which a colleague answered and the author resolved.
func retroThreads(t *testing.T, answered, edited string) string {
	t.Helper()

	note := func(id int, author, body string) map[string]any {
		return map[string]any{
			"id": "N" + author, "databaseId": id, "body": body, "author": map[string]any{"login": author},
		}
	}

	thread := func(id string, resolved bool, line int, notes ...map[string]any) map[string]any {
		return map[string]any{
			"id": id, "isResolved": resolved, "isOutdated": false, "path": "testdata/fixture/sample.go",
			"line": line, "originalLine": line, "diffSide": "RIGHT", "comments": map[string]any{"nodes": notes},
		}
	}

	body := map[string]any{"data": map[string]any{
		"viewer": map[string]any{"login": "author"},
		"repository": map[string]any{"pullRequest": map[string]any{
			"title": "a change", "body": "", "additions": 1, "deletions": 0,
			"author": map[string]any{"login": "author"}, "labels": map[string]any{"nodes": []any{}},
			"comments": map[string]any{"nodes": []any{}},
			"reviewThreads": map[string]any{"nodes": []any{
				thread("T1", true, 19, note(101, "author", answered), note(102, "pat", "Wrapped it, thanks.")),
				thread("T2", false, 28, note(103, "author", edited)),
			}},
		}},
	}}

	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}

	return string(raw)
}

// TestRetro posts a review whose comments the author left alone, rewrote, and
// wrote themselves, then reads the history back with the threads GitHub holds.
// It is the whole path: the record post writes, the window, and the query.
func TestRetro(t *testing.T) {
	t.Parallel()

	dir := workspace(t, "triaged.toml")
	staged := artifact.Path(stored(t, dir), 2)

	r, err := artifact.Load(staged)
	if err != nil {
		t.Fatal(err)
	}

	r.Comments[0].StagedBody = r.Comments[0].Body
	r.Comments[1].StagedBody = "the agent's first draft of the parse-error comment"

	if err := artifact.Save(staged, r); err != nil {
		t.Fatal(err)
	}

	answered, edited := r.Comments[0].Body, r.Comments[1].Body

	posted := runCLI(t, ghcassette.Start(t, cassettePath(t, "post-review")), dir, "post", "2")
	if posted.code != 0 {
		t.Fatalf("post failed: %s%s", posted.stdout, posted.stderr)
	}

	read := func() string {
		return deriveFrom(t, "post-review", "retro", func(c *ghcassette.Cassette) {
			in := threadInteraction(t)[0]
			in.Stdout = retroThreads(t, answered, edited)
			c.Interactions = []ghcassette.Interaction{in}
		})
	}

	s := ghcassette.Replay(t, read())

	res := runCLI(t, s, dir, "retro", "KyleKing/second-look#2", "--json")
	if res.code != 0 {
		t.Fatalf("retro failed: %s%s", res.stdout, res.stderr)
	}

	s.RequireAllPlayed(t)

	requireRetroRows(t, res.stdout)

	text := runCLI(t, ghcassette.Replay(t, read()), dir, "retro", "--since", "7d")
	if text.code != 0 || !strings.Contains(text.stdout, "1 unchanged, 1 edited, 1 added, 2 skipped") {
		t.Errorf("the text form: code %d\n%s%s", text.code, text.stdout, text.stderr)
	}
}

func requireRetroRows(t *testing.T, stdout string) {
	t.Helper()

	var rows []retro.Row
	if err := json.Unmarshal([]byte(stdout), &rows); err != nil {
		t.Fatalf("reading the rows: %v\n%s", err, stdout)
	}

	byID := map[string]retro.Row{}
	for i := range rows {
		byID[rows[i].ID] = rows[i]
	}

	for id, want := range map[string]string{
		"unwrapped-read-error":  retro.Unchanged,
		"swallowed-parse-error": retro.Edited,
		"zero-is-not-empty":     retro.Added,
		"hand-rolled-split":     retro.Skipped,
	} {
		if got := byID[id].Outcome; got != want {
			t.Errorf("%s is %q, want %q", id, got, want)
		}
	}

	first := byID["unwrapped-read-error"].Thread
	if first == nil || !first.Resolved || len(first.Replies) != 1 || first.Replies[0].Author != "pat" {
		t.Errorf("the answered thread = %+v, want resolved with pat's reply", first)
	}

	if got := byID["swallowed-parse-error"]; got.StagedBody == got.Body || got.Thread == nil || got.Thread.Resolved {
		t.Errorf("the edited comment lost its staged text or its open thread: %+v", got)
	}

	if byID["hand-rolled-split"].SkipReason == "" || byID["hand-rolled-split"].Note == "" {
		t.Error("a skipped comment lost its reason or note")
	}
}
