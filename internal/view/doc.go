// Package view holds what the command line (internal/cli) and the
// interactive screen (internal/tui) both show: sizes, account and
// attachment labels, message lines, the text a search matches, the kinds of
// chats an account's scope tracks, what the cache may lose, and the next
// step before a first sync.
//
// It sits between the two front ends and the vault, pipeline, export and
// source packages. It never imports internal/cli, internal/tui or Bubble
// Tea, and it does not print or draw: callers pass a style where one is
// needed.
//
// Functions whose words depend on the language take tr, which maps English
// copy to the reader's language. A nil tr is the command line's plain
// English. The copy passed to tr must be a string literal: the zh catalog
// test in internal/tui reads this package for tr("...") calls too.
package view

// orEnglish is tr, or the identity when tr is nil.
func orEnglish(tr func(string) string) func(string) string {
	if tr == nil {
		return func(s string) string { return s }
	}
	return tr
}
