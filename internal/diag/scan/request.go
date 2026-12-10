package scan

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// Report is one requested run as note text. Failed is true for every run that
// did not exit clean, a missing binary included.
type Report struct {
	Text   string
	Failed bool
}

// Request runs a checker on demand. A run that could not happen is a Report
// too, so it is never mistaken for a clean one.
func Request(ctx context.Context, dir string, argv []string) Report {
	head := "$ " + strings.Join(argv, " ")

	stdout, stderr, err := Exec(ctx, dir, argv)

	switch {
	case errors.Is(err, exec.ErrNotFound):
		missing := fmt.Sprintf("not run: %s is not on the PATH, so nothing was checked", argv[0])

		return Report{Text: head + "\n" + missing, Failed: true}
	case err != nil:
		return Report{Text: join(head, fmt.Sprintf("failed: %v", err), stdout, stderr), Failed: true}
	}

	return Report{Text: join(head, "", stdout, stderr)}
}

// join lays a run out as command, failure, and streams. A run that printed
// nothing says so, because a blank section reads as a pass.
func join(head, failure string, stdout []byte, stderr string) string {
	parts := []string{head}
	if failure != "" {
		parts = append(parts, failure)
	}

	out, errs := strings.TrimSpace(string(stdout)), strings.TrimSpace(stderr)

	if out != "" {
		parts = append(parts, out)
	}

	if errs != "" {
		parts = append(parts, "stderr:\n"+errs)
	}

	if out == "" && errs == "" {
		parts = append(parts, "printed nothing")
	}

	return strings.Join(parts, "\n")
}
