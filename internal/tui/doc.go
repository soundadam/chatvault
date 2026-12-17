// Package tui is chatvault's interactive screen: a Bubble Tea v2 program
// with seven tabs (1 Curate, 2 Chats, 3 Contacts, 4 Media, 5 Search,
// 6 Sources, 7 Storage), first-run onboarding, a guided tour, the demo, the
// export drawer, and English and Chinese copy. See internal/tui/README.md
// for the file map.
//
// Run opens it on a vault and RunDemo on a made-up one. Both take a Config,
// which is all the screen sees of its caller: this package never imports
// internal/cli. It draws with internal/tui/kit and shares labels, filters
// and setup diagnosis with the command line through internal/view.
//
// Key invariants:
//   - Global `s` syncs every configured account. Syncing one account is
//     `s` (`s sync this`) or `C` on 6 Sources.
//   - `A` is a view filter on screens 2–5 and switches only 1 Curate's own
//     account (srcID); neither changes what global `s` syncs.
//   - Every l.T / l.Tf / l.Tn call here, and every tr call in internal/view,
//     must use a literal key present in the Chinese catalog, with zero
//     unused keys (enforced by TestZHCatalogComplete).
//   - Tests must use t.TempDir(), never ~/Documents/ChatVault.
package tui
