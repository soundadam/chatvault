// Package cli implements chatvault's Cobra CLI commands and Bubble Tea v2 TUI.
//
// It currently spans three concerns (see internal/cli/README.md for the full
// file map and the planned extraction of the TUI and shared hub helpers):
//
//   - CLI commands: Cobra command tree, flags, and terminal/JSON output
//     (root.go, cmd_*.go, scope.go, contacts.go, search.go, setup.go, mcp.go).
//   - Shared hub helpers: disk usage/cleanup (storage.go) and platform/account
//     probing (platform_probe.go), used by both CLI commands and TUI screens.
//   - Interactive TUI: 7-tab Bubble Tea v2 shell (1 Curate, 2 Chats,
//     3 Contacts, 4 Media, 5 Search, 6 Sources, 7 Storage), onboarding, guided
//     tour, export drawer, and EN/ZH i18n (tui*.go, composing internal/cli/tui).
//
// Key invariants:
//   - Global `s` syncs every configured account; single-account sync lives on
//     6 Sources (`s sync this` / `C`).
//   - `A` is a view filter on screens 2–5 and switches only 1 Curate's local
//     account (srcID); neither changes what global `s` syncs.
//   - Every l.T / l.Tf / l.Tn call must use a literal key present in
//     tui_i18n_zh.go, with zero unused keys (enforced by TestZHCatalogComplete).
//   - Tests must use t.TempDir(), never ~/Documents/ChatVault.
package cli
