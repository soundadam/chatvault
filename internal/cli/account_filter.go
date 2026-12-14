package cli

import (
	"cmp"
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/soundadam/chatvault/internal/source"
	"github.com/soundadam/chatvault/internal/vault"
)

// accountScope is the --account filter of a browse command: the vault's
// sources and, once loaded, the one the flag names.
type accountScope struct {
	name    string
	sources []vault.Source
	only    int64 // source ID; 0: every account
}

// flag adds --account to cmd.
func (s *accountScope) flag(cmd *cobra.Command) {
	cmd.Flags().StringVar(&s.name, "account", "",
		"only this WeChat account: its directory ID, username or source number (default: every account)")
}

// load reads the vault's sources and resolves --account against them.
func (s *accountScope) load(ctx context.Context, v *vault.Vault) error {
	var err error
	if s.sources, err = v.Sources(ctx); err != nil {
		return err
	}
	if s.name == "" {
		return nil
	}
	src, err := findSource(s.sources, s.name)
	if err != nil {
		return err
	}
	s.only = src.ID
	return nil
}

// has says whether rows of source id pass the filter.
func (s *accountScope) has(id int64) bool { return s == nil || s.only == 0 || s.only == id }

// ids is the filter as a source list: nil for every account.
func (s *accountScope) ids() []int64 {
	if s == nil || s.only == 0 {
		return nil
	}
	return []int64{s.only}
}

// multi says whether rows can come from more than one account, so they
// need the account named.
func (s *accountScope) multi() bool { return s != nil && s.only == 0 && len(s.sources) > 1 }

// label names source id's account.
func (s *accountScope) label(id int64) string { return sourceLabel(s.sources, id) }

// hint adds "pass --account" to err when the vault has several accounts and
// none was picked.
func (s *accountScope) hint(err error) error {
	if err == nil || !s.multi() {
		return err
	}
	return fmt.Errorf("%w; or narrow it to one account with --account <id> (%s)", err, accountList(s.sources))
}

// findSource is the source whose "<platform>:<account>", account directory ID,
// self username or number is name; a path counts by its last element.
func findSource(sources []vault.Source, name string) (vault.Source, error) {
	name = strings.TrimSpace(name)
	if plat, acct := source.ParseRef(name); plat != "" {
		for _, s := range sources {
			if strings.EqualFold(s.Platform, plat) && (s.Account == acct || s.Self == acct || strings.EqualFold(s.Account, acct)) {
				return s, nil
			}
		}
		return vault.Source{}, fmt.Errorf("no account %q in this vault; it has %s", name, accountList(sources))
	}
	for _, match := range []func(vault.Source) bool{
		func(s vault.Source) bool { return s.Account == name },
		func(s vault.Source) bool { return s.Self == name },
		func(s vault.Source) bool { return strconv.FormatInt(s.ID, 10) == name },
		func(s vault.Source) bool { return s.Account == filepath.Base(filepath.Clean(name)) },
		func(s vault.Source) bool {
			return strings.EqualFold(s.Account, name) || strings.EqualFold(s.Self, name)
		},
	} {
		if i := slices.IndexFunc(sources, match); i >= 0 {
			return sources[i], nil
		}
	}
	if len(sources) == 0 {
		return vault.Source{}, fmt.Errorf("no account %q: the vault has none yet; run `chatvault sync` first", name)
	}
	return vault.Source{}, fmt.Errorf("no account %q in this vault; it has %s", name, accountList(sources))
}

func multiPlatformSources(sources []vault.Source) bool {
	var first string
	for _, s := range sources {
		if first == "" {
			first = s.Platform
		} else if s.Platform != first {
			return true
		}
	}
	return false
}

// sourceLabel names a source by its account directory ID, else its
// username, else its number. When the vault holds multiple platforms, it
// prefixes the platform tag ("WX · ", "QQ · ").
func sourceLabel(sources []vault.Source, id int64) string {
	if i := slices.IndexFunc(sources, func(s vault.Source) bool { return s.ID == id }); i >= 0 {
		s := sources[i]
		name := s.Account
		if name == "" {
			name = s.Self
		}
		if name != "" {
			if multiPlatformSources(sources) {
				return source.PlatformTag(s.Platform) + ":" + name
			}
			return name
		}
	}
	return "source " + strconv.FormatInt(id, 10)
}

// accountList is "wxid_a_1234 (wxid_a), wxid_b_5678 (wxid_b)".
func accountList(sources []vault.Source) string {
	var out []string
	for _, s := range sources {
		l := sourceLabel(sources, s.ID)
		if s.Self != "" && s.Self != l {
			l += " (" + s.Self + ")"
		}
		out = append(out, l)
	}
	return strings.Join(out, ", ")
}

// ambiguousChat lists the chats q matched, with their accounts when the
// vault has several.
func ambiguousChat(hit []*vault.Chat, q string, scope *accountScope) error {
	var names []string
	for _, c := range hit[:min(len(hit), 8)] {
		n := c.Name() + " (" + c.Chat
		if scope.multi() {
			n += " in " + scope.label(c.SourceID)
		}
		names = append(names, n+")")
	}
	err := fmt.Errorf("%d chats match %q: %s", len(hit), q, strings.Join(names, ", "))
	if !scope.multi() {
		return err
	}
	accounts := map[int64]bool{}
	for _, c := range hit {
		accounts[c.SourceID] = true
	}
	if len(accounts) < 2 {
		return err
	}
	return fmt.Errorf("%w; pass --account <id> to pick one", err)
}

// chats keeps the chats of the account picked, numbered as `chats` lists
// them with the same --account.
func (s *accountScope) chats(all []vault.Chat) []vault.Chat {
	if s.only == 0 {
		return all
	}
	return slices.DeleteFunc(all, func(c vault.Chat) bool { return c.SourceID != s.only })
}

// findChat loads the scope and resolves q among its chats.
func (s *accountScope) findChat(ctx context.Context, v *vault.Vault, q string) (*vault.Chat, error) {
	if err := s.load(ctx, v); err != nil {
		return nil, err
	}
	chats, err := v.Chats(ctx)
	if err != nil {
		return nil, err
	}
	return findChat(s.chats(chats), q, s)
}

// resolveContact loads the scope and resolves arg among its contacts.
func (s *accountScope) resolveContact(ctx context.Context, v *vault.Vault, arg string) (int64, string, error) {
	if err := s.load(ctx, v); err != nil {
		return 0, "", err
	}
	src, user, err := v.ResolveContactIn(ctx, arg, s.ids())
	if err != nil && strings.Contains(err.Error(), "give <source>:<username>") {
		err = s.hint(err) // matched in several places
	}
	return src, user, err
}

// exportAccounts resolves `export add --account` values to account
// directory IDs, which is how export.Config names them.
func exportAccounts(ctx context.Context, v *vault.Vault, names []string) ([]string, error) {
	if len(names) == 0 {
		return nil, nil
	}
	sources, err := v.Sources(ctx)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, n := range names {
		for _, n := range strings.Split(n, ",") {
			if n = strings.TrimSpace(n); n == "" {
				continue
			}
			s, err := findSource(sources, n)
			if err != nil {
				return nil, err
			}
			out = append(out, cmp.Or(s.Account, s.Self))
		}
	}
	return out, nil
}
