// Package lookback collects what merged in a window into a ledger.
//
// Commit mode reads the first-parent commits of a repository's default branch,
// for repositories that land on main without pull requests. Each entry is keyed
// by SHA, which never changes, so the expensive facts (slop-strata's aftermath)
// are cached by SHA and a rerun over an overlapping window analyzes only new
// commits.
//
// Pull request mode extends the same ledger: it adds a collector that yields
// Commit-shaped entries keyed by merge SHA and sets Ledger.Mode, and reuses
// Escape, Aftermath, and the Store unchanged.
package lookback
