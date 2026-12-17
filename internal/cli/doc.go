// Package cli implements chatvault's Cobra command line: the command tree,
// flags, and terminal and JSON output. See internal/cli/README.md for the
// file map.
//
// The interactive screen is internal/tui. The `ui` and `demo` commands start
// it with a tui.Config built from the App (cmd_ui.go, cmd_demo.go), and
// setup_runner.go runs an account's setup for it on the terminal. Labels,
// filters, scope tracks, cache pruning and setup diagnosis that both show
// live in internal/view.
//
// Key invariants:
//   - `chatvault sync` covers every configured account unless told otherwise,
//     and the screen's global `s` does the same.
//   - Output is English; scope listings keep their script-friendly tokens
//     (backfill, in, out·kept, out).
//   - Tests must use t.TempDir(), never ~/Documents/ChatVault.
package cli
