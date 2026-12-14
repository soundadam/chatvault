package cli

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/soundadam/chatvault/internal/pipeline"
	"github.com/soundadam/chatvault/internal/vault"
	"github.com/soundadam/chatvault/internal/wechat"
)

// keyCoverage measures which databases keys open; a variable so tests need
// no encrypted databases.
var keyCoverage = wechat.KeyCoverage

func (app *App) newCheckCommand() *cobra.Command {
	return &cobra.Command{
		Use:     "check",
		Short:   "Check that WeChat, the keys and the vault are in order, and say what to fix",
		GroupID: groupSetup,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c := &checker{w: app.Out, ok: true}
			accts, err := wechat.Accounts(wechat.Root())
			if err != nil {
				c.say(false, "", "%v", err)
			} else {
				accts = wechat.ByRecentActivity(accts)
				c.say(true, "", "WeChat 4.x accounts under %s: %d", wechat.Root(), len(accts))
			}
			for _, a := range accts {
				err := a.CheckLayout()
				c.say(err == nil, "log in to this account in WeChat 4.x and let it load your chats", "account %s: %v", a.ID(), errOrOK(err))
			}
			if !vault.Exists(app.VaultDir) {
				fmt.Fprintf(app.Out, "      vault %s does not exist yet; `keys import` or `sync` creates it\n", app.VaultDir)
			} else {
				v, err := vault.Open(app.VaultDir)
				c.say(err == nil, "", "vault %s (schema %d): %v", app.VaultDir, vault.SchemaVersion(), errOrOK(err))
				if err == nil {
					c.keys(v, accts)
					v.Close()
				}
			}
			if !c.ok {
				return errors.New("some checks failed; fix the first → above and run `chatvault check` again")
			}
			if h := app.diagnose(cmd.Context()).hint(); h != "" {
				fmt.Fprintf(app.Out, "next: %s\n", h)
			}
			return nil
		},
	}
}

// checker prints checks, remembering whether any failed.
type checker struct {
	w  io.Writer
	ok bool
}

// say prints a check; a failed one is followed by what to do.
func (c *checker) say(good bool, fix, format string, a ...any) {
	mark := "ok  "
	if !good {
		mark, c.ok = "FAIL", false
	}
	fmt.Fprintf(c.w, "%s  %s\n", mark, fmt.Sprintf(format, a...))
	if !good && fix != "" {
		fmt.Fprintf(c.w, "      → %s\n", fix)
	}
}

// skip prints something left out on purpose; it fails nothing.
func (c *checker) skip(format string, a ...any) {
	fmt.Fprintf(c.w, "skip  %s\n", fmt.Sprintf(format, a...))
}

// note prints a detail under the check before it.
func (c *checker) note(format string, a ...any) {
	fmt.Fprintf(c.w, "      %s\n", fmt.Sprintf(format, a...))
}

// keys checks the keys of every account sync covers. Missing keys fail only
// when no account has any; otherwise an account without them is one sync
// leaves out, and the check says how to include it.
func (c *checker) keys(v *vault.Vault, accts []wechat.Account) {
	var keyed int
	for _, a := range accts {
		if pipeline.HasKeys(v, a) {
			keyed++
		}
	}
	for _, a := range accts {
		switch {
		case pipeline.HasKeys(v, a):
			c.accountKeys(v, a, len(accts) > 1)
		case keyed > 0:
			c.skip("account %s: not configured (run `chatvault keys extract --account %s` to include it)", a.ID(), a.ID())
		default:
			c.say(false, keysFix(a, len(accts) > 1), "keys for %s: not imported", a.ID())
		}
	}
}

// keysFix is how to get keys for a; with several accounts it names a.
func keysFix(a wechat.Account, several bool) string {
	if several {
		return fmt.Sprintf("run `chatvault keys extract --account %s` (or `chatvault keys import --account %s keys.json`)", a.ID(), a.ID())
	}
	return "run `chatvault keys extract` (or `chatvault keys import keys.json`)"
}

// accountKeys reports whether a's keys open the databases sync reads; a
// database sync does not read is only mentioned.
func (c *checker) accountKeys(v *vault.Vault, a wechat.Account, several bool) {
	keys, err := wechat.LoadKeys(pipeline.KeysPath(v, a))
	if err != nil {
		c.say(false, keysFix(a, several), "keys for %s: %v", a.ID(), err)
		return
	}
	opened, missing, err := keyCoverage(a, keys)
	if err != nil {
		c.say(false, "", "keys for %s: %v", a.ID(), err)
		return
	}
	var essential, aux []string
	nEssential := 0
	for _, db := range opened {
		if pipeline.EssentialDB(db) {
			nEssential++
		}
	}
	for _, db := range missing {
		if pipeline.EssentialDB(db) {
			essential = append(essential, db)
		} else {
			aux = append(aux, db)
		}
	}
	nEssential += len(essential)
	if len(essential) > 0 {
		c.say(false, "open more chats and contacts in WeChat, then "+keysFix(a, several),
			"keys for %s: %d keys open %d of %d databases sync reads; no key for %s",
			a.ID(), len(keys), nEssential-len(essential), nEssential, strings.Join(essential, ", "))
	} else {
		c.say(true, "", "keys for %s: %d keys open all %d databases sync reads", a.ID(), len(keys), nEssential)
	}
	if len(aux) > 0 {
		c.note("%d auxiliary database%s no key opens, which sync does not read: %s",
			len(aux), plural(len(aux)), strings.Join(aux, ", "))
	}
}
