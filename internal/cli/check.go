package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/soundadam/chatvault/internal/pipeline"
	"github.com/soundadam/chatvault/internal/source"
	sourceall "github.com/soundadam/chatvault/internal/source/all"
	"github.com/soundadam/chatvault/internal/vault"
	"github.com/soundadam/chatvault/internal/wechat"
)

// keyCoverage measures which WeChat databases keys open; a variable so tests
// need no encrypted databases.
var keyCoverage = wechat.KeyCoverage

func (app *App) newCheckCommand() *cobra.Command {
	var platform string
	cmd := &cobra.Command{
		Use:     "check",
		Short:   "Check local accounts, database keys and the vault, and say what to fix",
		GroupID: groupSetup,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			sourceall.Register()
			sourceall.WeChatDriver.KeyCoverageHook = keyCoverage
			defer func() { sourceall.WeChatDriver.KeyCoverageHook = nil }()

			c := &checker{w: app.Out, ok: true}
			var drivers []source.Driver
			if platform != "" {
				d, ok := source.Get(platform)
				if !ok {
					return fmt.Errorf("unknown platform %q (supported: %s)", platform, strings.Join(source.PlatformNames(), ", "))
				}
				drivers = []source.Driver{d}
			} else {
				drivers = source.All()
			}

			var allAccts []source.Account
			var missingErrs []error
			for _, d := range drivers {
				accts, err := d.Discover()
				if err != nil {
					if errors.Is(err, os.ErrNotExist) || errors.Is(err, wechat.ErrNoWeChat) {
						missingErrs = append(missingErrs, err)
						continue
					}
					c.say(false, "", "%s: %v", d.DisplayName(), err)
					continue
				}
				c.say(true, "", "%s accounts under %s: %d", d.DisplayName(), d.Root(), len(accts))
				for _, a := range accts {
					err := d.CheckLayout(a)
					c.say(err == nil, fmt.Sprintf("log in to this account in %s and let it load your chats", d.DisplayName()),
						"account %s: %v", a.ID, errOrOK(err))
				}
				allAccts = append(allAccts, accts...)
			}
			if len(allAccts) == 0 && len(missingErrs) > 0 {
				c.say(false, "", "%v", missingErrs[0])
			}

			if !vault.Exists(app.VaultDir) {
				fmt.Fprintf(app.Out, "      vault %s does not exist yet; `keys import` or `sync` creates it\n", app.VaultDir)
			} else {
				v, err := vault.Open(app.VaultDir)
				c.say(err == nil, "", "vault %s (schema %d): %v", app.VaultDir, vault.SchemaVersion(), errOrOK(err))
				if err == nil {
					c.keys(v, allAccts)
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
	cmd.Flags().StringVar(&platform, "platform", "", "check only one platform: wechat, qq")
	return cmd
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

// keys checks the keys of every local account sync covers. Missing keys fail
// only when no account has any; otherwise an account without them is one sync
// leaves out, and the check says how to include it.
func (c *checker) keys(v *vault.Vault, accts []source.Account) {
	var keyed int
	for _, a := range accts {
		if pipeline.HasKeysFor(v, a) {
			keyed++
		}
	}
	for _, a := range accts {
		d, ok := source.Get(a.Platform)
		if !ok {
			continue
		}
		switch {
		case d.HasKeys(v, a):
			c.accountKeys(v, d, a, len(accts) > 1)
		case keyed > 0:
			c.skip("account %s: not configured (%s to include it)", a.ID, skipFix(d, a))
		default:
			c.say(false, d.KeyHint(a, len(accts) > 1), "keys for %s: not imported", a.ID)
		}
	}
}

func skipFix(d source.Driver, a source.Account) string {
	if a.Platform == "wechat" {
		return fmt.Sprintf("run `chatvault keys extract --account %s`", a.ID)
	}
	return d.KeyHint(a, true)
}

// accountKeys reports whether a's keys open the databases sync reads; a
// database sync does not read is only mentioned.
func (c *checker) accountKeys(v *vault.Vault, d source.Driver, a source.Account, several bool) {
	cov, err := d.CheckKeys(v, a)
	if err != nil {
		c.say(false, d.KeyHint(a, several), "keys for %s: %v", a.ID, err)
		return
	}
	var essential, aux []string
	nEssential := 0
	for _, db := range cov.Opened {
		if d.EssentialDB(db) {
			nEssential++
		}
	}
	for _, db := range cov.Missing {
		if d.EssentialDB(db) {
			essential = append(essential, db)
		} else {
			aux = append(aux, db)
		}
	}
	nEssential += len(essential)
	if len(essential) > 0 {
		fix := d.KeyHint(a, several)
		if a.Platform == "wechat" {
			fix = "open more chats and contacts in WeChat, then " + fix
		}
		c.say(false, fix,
			"keys for %s: %d keys open %d of %d databases sync reads; no key for %s",
			a.ID, cov.Keys, nEssential-len(essential), nEssential, strings.Join(essential, ", "))
	} else {
		c.say(true, "", "keys for %s: %d keys open all %d databases sync reads", a.ID, cov.Keys, nEssential)
	}
	if len(aux) > 0 {
		c.note("%d auxiliary database%s no key opens, which sync does not read: %s",
			len(aux), plural(len(aux)), strings.Join(aux, ", "))
	}
}
