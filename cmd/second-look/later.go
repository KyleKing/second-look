package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/kyleking/second-look/internal/humanize"
	"github.com/kyleking/second-look/internal/later"
)

var errUsageLater = errors.New("usage: second-look later [--json] | second-look later done <id>")

const laterWidth = 100

// laterCmd lists the follow-ups set aside while reviewing, or marks one done.
func laterCmd(args []string, stdout io.Writer) error {
	if len(args) == 2 && args[0] == "done" {
		if err := later.Remove(args[1]); err != nil {
			return fmt.Errorf("marking %s done: %w", args[1], err)
		}

		return write(stdout, "done "+args[1]+"\n")
	}

	asJSON, err := oneOf(args, errUsageLater, jsonArg)
	if err != nil {
		return err
	}

	entries, err := later.List()
	if err != nil {
		return fmt.Errorf("reading the follow-ups: %w", err)
	}

	if asJSON == jsonArg {
		if entries == nil {
			entries = []later.Entry{}
		}

		body, err := json.MarshalIndent(entries, "", "  ")
		if err != nil {
			return fmt.Errorf("encoding the follow-ups: %w", err)
		}

		return write(stdout, string(body)+"\n")
	}

	return write(stdout, renderLater(entries))
}

func renderLater(entries []later.Entry) string {
	if len(entries) == 0 {
		return "nothing set aside for later\n"
	}

	var out strings.Builder

	for i := range entries {
		e := &entries[i]
		at := ""

		if e.Path != "" {
			at = fmt.Sprintf("  %s:%d", e.Path, e.Line)
		}

		fmt.Fprintf(&out, "%s  %s#%d%s  %s\n", e.ID, e.Repository, e.Number, at, e.Date.Format("2006-01-02"))
		fmt.Fprintf(&out, "  %s\n", humanize.Clip(strings.Join(strings.Fields(e.Body), " "), laterWidth))

		if e.Note != "" {
			fmt.Fprintf(&out, "  note: %s\n", humanize.Clip(strings.Join(strings.Fields(e.Note), " "), laterWidth))
		}
	}

	fmt.Fprintf(&out, "\n%s; second-look later done <id> removes one\n", humanize.Plural(len(entries), "follow-up"))

	return out.String()
}
