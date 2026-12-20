package lookback

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
)

// ErrNoSlopStrata reports slop-strata missing from PATH. Collect records it as
// a note and carries on without aftermath.
var ErrNoSlopStrata = errors.New("slop-strata is not on PATH")

// maxAnswer bounds one JSON line; each carries slop-strata's metric docs.
const maxAnswer = 64 << 20

// AftermathDays is how far past a commit slop-strata looks for rework.
const AftermathDays = 7

// Pair is one commit and the parent it is scored against.
type Pair struct{ Base, Rev string }

// Scored is slop-strata's answer for one pair: the aftermath, or why it has none.
type Scored struct {
	Aftermath *Aftermath
	Err       string
}

type envelope struct {
	Error  string `json:"error"`
	Result *struct {
		Aftermath *Aftermath `json:"aftermath"`
	} `json:"result"`
}

// scoreAftermath asks slop-strata, run in dir, for the aftermath of every pair
// in one process, and returns the answers keyed by the pair's Rev.
func scoreAftermath(ctx context.Context, dir string, pairs []Pair) (map[string]Scored, error) {
	bin, err := exec.LookPath("slop-strata")
	if err != nil {
		return nil, ErrNoSlopStrata
	}

	var in strings.Builder
	for _, p := range pairs {
		in.WriteString(p.Base + " " + p.Rev + "\n")
	}

	//nolint:gosec // bin came from LookPath and the arguments are constants
	cmd := exec.CommandContext(ctx, bin, "change", "--pairs", "-", "--json",
		"--aftermath", strconv.Itoa(AftermathDays))
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(in.String())

	var stderr bytes.Buffer

	cmd.Stderr = &stderr

	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("slop-strata change --pairs: %w: %s", err, strings.TrimSpace(stderr.String()))
	}

	return readPairs(out, pairs)
}

// readPairs matches JSON Lines output to the pairs sent, which slop-strata
// answers in order.
func readPairs(out []byte, pairs []Pair) (map[string]Scored, error) {
	scanner := bufio.NewScanner(bytes.NewReader(out))
	scanner.Buffer(nil, maxAnswer)

	got := make(map[string]Scored, len(pairs))

	for i := 0; scanner.Scan(); i++ {
		if i >= len(pairs) {
			return nil, fmt.Errorf("%w: more answers than pairs", errBadScore)
		}

		var env envelope
		if err := json.Unmarshal(scanner.Bytes(), &env); err != nil {
			return nil, fmt.Errorf("reading slop-strata's answer for %s: %w", pairs[i].Rev, err)
		}

		got[pairs[i].Rev] = scoredOf(&env)
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("reading slop-strata's output: %w", err)
	}

	if len(got) != len(pairs) {
		return nil, fmt.Errorf("%w: %d answers for %d pairs", errBadScore, len(got), len(pairs))
	}

	return got, nil
}

var errBadScore = errors.New("slop-strata answered out of step")

func scoredOf(env *envelope) Scored {
	switch {
	case env.Error != "":
		return Scored{Err: env.Error}
	case env.Result == nil || env.Result.Aftermath == nil:
		return Scored{Err: "no aftermath in the result"}
	default:
		return Scored{Aftermath: env.Result.Aftermath}
	}
}
