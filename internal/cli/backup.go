package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/soundadam/chatvault/internal/backup"
	"github.com/soundadam/chatvault/internal/pipeline"
	"github.com/soundadam/chatvault/internal/vault"
)

func (app *App) newBackupCommand() *cobra.Command {
	var force bool
	cmd := &cobra.Command{
		Use:   "backup",
		Short: "Copy the vault to every backup target (or manage targets)",
		Long: `A backup target is a folder, such as one in Google Drive or on a NAS, that
gets a copy of vault.sqlite: a consistent snapshot, zstd-compressed and, with
recipients, encrypted with age. Each copy is named vault-<UTC time>.sqlite.zst
(.age when encrypted) and has a .sha256 file beside it. A target is skipped
when the vault has not changed since its last copy, and keeps its newest
--keep copies.

sync runs the backup targets after the exports. Only vault.sqlite is copied,
and with --include-media the archived media/ files: keys.json never leaves
the machine, the WeChat copies can be made again, and exports can be rebuilt
from the vault. Media are copied incrementally, each file once: a plain
target mirrors them under media/ with a MANIFEST.sha256, an encrypted one
keeps each file encrypted under media-age/ with a name that gives nothing
away. Check a target with ` + "`chatvault backup verify`" + `.

Encrypt anything that leaves the machine. Make a key once, keep the key file
off the backup drive (a password manager is a good home), and give the
target its public key:

  chatvault backup keygen ~/.config/chatvault/backup.key
  chatvault backup add gdrive --dir "~/Library/CloudStorage/GoogleDrive-…/My Drive/ChatVault" \
      --recipients-file ~/.config/chatvault/backup.key`,
		GroupID: groupSync,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return app.runBackups(cmd, "", force)
		},
	}
	cmd.Flags().BoolVar(&force, "force", false, "copy even if the vault has not changed")

	list := &cobra.Command{
		Use:   "list",
		Short: "List backup targets",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			v, err := app.open(false)
			if err != nil {
				return err
			}
			defer v.Close()
			ts, err := backup.Targets(cmd.Context(), v)
			if err != nil {
				return err
			}
			tw := tabwriter.NewWriter(app.Out, 0, 0, 2, ' ', 0)
			fmt.Fprintln(tw, "NAME\tENCRYPTED\tMEDIA\tKEEP\tCOPIES\tLAST\tDIR")
			for _, t := range ts {
				last := "never"
				if t.Updated > 0 {
					last = time.Unix(t.Updated, 0).Format("2006-01-02 15:04")
				}
				keep := "all"
				if t.Config.Keep > 0 {
					keep = fmt.Sprint(t.Config.Keep)
				}
				copies := "?"
				if cs, err := backup.Copies(t.Dir); err == nil {
					copies = fmt.Sprint(len(cs))
				}
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
					t.Name, yesNo(t.Encrypted()), yesNo(t.Config.IncludeMedia), keep, copies, last, t.Dir)
			}
			return tw.Flush()
		},
	}

	var (
		dir      string
		rcpts    []string
		rcptFile string
		plain    bool
		keep     int
		media    bool
	)
	add := &cobra.Command{
		Use:   "add <name>",
		Short: "Add or change a backup target",
		Example: `  chatvault backup add gdrive --dir "~/Library/CloudStorage/GoogleDrive-…/My Drive/ChatVault" --recipient age1pq1…
  chatvault backup add nas --dir /Volumes/home/ChatVault --recipients-file ~/.config/chatvault/backup.key --keep 30
  chatvault backup add usb --dir /Volumes/USB/ChatVault --plain --include-media`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if rcptFile != "" {
				more, err := backup.ReadRecipients(expandHome(rcptFile))
				if err != nil {
					return err
				}
				rcpts = append(rcpts, more...)
			}
			if plain == (len(rcpts) > 0) {
				return errors.New("say how copies are stored: --recipient / --recipients-file to encrypt them, or --plain")
			}
			v, err := app.open(true)
			if err != nil {
				return err
			}
			defer v.Close()
			if err := backup.Save(cmd.Context(), v, args[0], expandHome(dir), backup.Config{Recipients: rcpts, Keep: keep, IncludeMedia: media}); err != nil {
				return err
			}
			fmt.Fprintf(app.Out, "backup %s saved; `chatvault backup` (and every sync) writes it\n", args[0])
			if plain {
				fmt.Fprintln(app.Out, "copies are not encrypted: anyone who can read the folder can read every chat")
			}
			return nil
		},
	}
	add.Flags().StringVar(&dir, "dir", "", "where to put the copies (required)")
	add.Flags().StringSliceVar(&rcpts, "recipient", nil, "age public key (age1…) to encrypt to; repeatable")
	add.Flags().StringVar(&rcptFile, "recipients-file", "", "file of age public keys, or an identity file from `backup keygen`")
	add.Flags().BoolVar(&plain, "plain", false, "store copies unencrypted")
	add.Flags().IntVar(&keep, "keep", backup.DefaultKeep, "how many copies to keep (0 keeps all)")
	add.Flags().BoolVar(&media, "include-media", false, "also back up the archived media/ files (incrementally; each file is written once)")
	add.MarkFlagRequired("dir")

	rm := &cobra.Command{
		Use:   "rm <name>",
		Short: "Forget a backup target (its copies stay)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			v, err := app.open(false)
			if err != nil {
				return err
			}
			defer v.Close()
			return backup.Remove(cmd.Context(), v, args[0])
		},
	}

	var runForce bool
	run := &cobra.Command{
		Use:   "run [name]",
		Short: "Back up to one target, or all",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := ""
			if len(args) > 0 {
				name = args[0]
			}
			return app.runBackups(cmd, name, runForce)
		},
	}
	run.Flags().BoolVar(&runForce, "force", false, "copy even if the vault has not changed")

	keygen := &cobra.Command{
		Use:   "keygen <identity-file>",
		Short: "Make an age key for encrypted backups",
		Long: `keygen writes a new age identity (private key) to the file, readable only by
you, and prints its public key for backup add --recipient. Without the
identity file the copies cannot be restored: keep it somewhere safe that is
not the backup drive.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			path := expandHome(args[0])
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				return err
			}
			r, err := backup.Keygen(path)
			if err != nil {
				return err
			}
			fmt.Fprintf(app.Err, "identity written to %s; keep it off the backup drive\n", path)
			fmt.Fprintln(app.Out, r)
			return nil
		},
	}

	var (
		to, identity string
		noMedia      bool
	)
	restore := &cobra.Command{
		Use:   "restore <copy> --to <vault dir>",
		Short: "Turn a backup copy back into a vault",
		Long: `restore checks the copy against its .sha256 file, decrypts and decompresses
it into <vault dir>/vault.sqlite and checks the database. Media backed up
beside the copy go to <vault dir>/media, each checked against its sha256;
damaged ones are reported and left out. It never overwrites: restore to a
new directory, look at it with --vault, then move it into place yourself.
Keys are not in the backup; import them again with ` + "`chatvault keys import`" + `
before the next sync.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ids, err := readIdentities(identity)
			if err != nil {
				return err
			}
			src := expandHome(args[0])
			_, sealed := backup.MediaIn(filepath.Dir(src))
			if !noMedia && sealed && len(ids) == 0 {
				return errors.New("the media beside this copy are encrypted; pass the identity file (--identity), or --no-media")
			}
			dst := filepath.Join(expandHome(to), "vault.sqlite")
			if err := backup.Restore(cmd.Context(), src, dst, ids); err != nil {
				return err
			}
			v, err := vault.Open(filepath.Dir(dst))
			if err != nil {
				return fmt.Errorf("restored, but the vault does not open: %w", err)
			}
			s, err := v.Stats(cmd.Context())
			v.Close()
			if err != nil {
				return err
			}
			fmt.Fprintf(app.Out, "restored %s: %d messages in %d chats\n", dst, s.Messages, s.Chats)
			var merr error
			if plain, sealed := backup.MediaIn(filepath.Dir(src)); !noMedia && (plain || sealed) {
				mr, err := backup.RestoreMedia(cmd.Context(), filepath.Dir(src), filepath.Dir(dst), ids)
				if err != nil {
					return fmt.Errorf("restoring media: %w", err)
				}
				fmt.Fprintf(app.Out, "restored %d media files (%s) to %s", mr.Files, humanSize(mr.Bytes), filepath.Join(filepath.Dir(dst), "media"))
				if mr.Existing > 0 {
					fmt.Fprintf(app.Out, "; %d already there, left alone", mr.Existing)
				}
				fmt.Fprintln(app.Out)
				merr = printMediaProblems(app.Out, mr)
			}
			fmt.Fprintf(app.Out, "look at it with `chatvault --vault %s status`\n", filepath.Dir(dst))
			return merr
		},
	}
	restore.Flags().StringVar(&to, "to", "", "directory for the restored vault (required; must not hold a vault.sqlite)")
	restore.Flags().StringVar(&identity, "identity", "", "age identity file, for encrypted copies and media")
	restore.Flags().BoolVar(&noMedia, "no-media", false, "restore only vault.sqlite, not the media beside it")
	restore.MarkFlagRequired("to")

	var verifyIdentity string
	verify := &cobra.Command{
		Use:   "verify <target name or dir>",
		Short: "Check a target's copies and media for damage",
		Long: `verify reads everything a backup target holds: each vault copy is checked
against its .sha256 file, each media file's sha256 against its name, and a
plain target's media/MANIFEST.sha256 for files that have gone. Encrypted
media are decrypted to be checked, which needs the identity file; without it
they are only counted. Nothing is changed.`,
		Example: `  chatvault backup verify usb
  chatvault backup verify gdrive --identity ~/.config/chatvault/backup.key
  chatvault backup verify /Volumes/USB/ChatVault`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ids, err := readIdentities(verifyIdentity)
			if err != nil {
				return err
			}
			dir, err := app.backupDir(cmd, args[0])
			if err != nil {
				return err
			}
			rep, err := backup.Verify(cmd.Context(), dir, ids)
			if err != nil {
				return err
			}
			fmt.Fprintf(app.Out, "copies    %d good\n", rep.Copies)
			for _, c := range rep.Damaged {
				fmt.Fprintf(app.Out, "          damaged: %s\n", c)
			}
			m := rep.Media
			fmt.Fprintf(app.Out, "media     %d good (%s)\n", m.Files, humanSize(m.Bytes))
			if m.Sealed > 0 {
				fmt.Fprintf(app.Out, "          %d encrypted files not checked; pass --identity to check them\n", m.Sealed)
			}
			merr := printMediaProblems(app.Out, m)
			if merr != nil {
				fmt.Fprintln(app.Out, "          delete the damaged files; the next `chatvault backup` writes them, and the missing ones, again")
			}
			if len(rep.Damaged) > 0 {
				return fmt.Errorf("%d copies in %s are damaged", len(rep.Damaged), dir)
			}
			if merr != nil {
				return merr
			}
			fmt.Fprintf(app.Out, "%s is intact\n", dir)
			return nil
		},
	}
	verify.Flags().StringVar(&verifyIdentity, "identity", "", "age identity file, to check encrypted media")

	cmd.AddCommand(list, add, rm, run, keygen, restore, verify)
	return cmd
}

// backupDir is the directory a target name stands for, or arg itself when it
// is a directory.
func (app *App) backupDir(cmd *cobra.Command, arg string) (string, error) {
	p := expandHome(arg)
	if st, err := os.Stat(p); err == nil && st.IsDir() {
		return p, nil
	}
	v, err := app.open(false)
	if err != nil {
		return "", err
	}
	defer v.Close()
	ts, err := backup.Targets(cmd.Context(), v)
	if err != nil {
		return "", err
	}
	for _, t := range ts {
		if t.Name == arg {
			return t.Dir, nil
		}
	}
	return "", fmt.Errorf("%s is neither a backup target nor a directory", arg)
}

// printMediaProblems lists damaged and missing media files and returns an
// error when there are any.
func printMediaProblems(w io.Writer, m backup.MediaReport) error {
	const most = 20
	for i, n := range m.Damaged {
		if i == most {
			fmt.Fprintf(w, "          … and %d more damaged\n", len(m.Damaged)-most)
			break
		}
		fmt.Fprintf(w, "          damaged: %s\n", n)
	}
	for i, n := range m.Missing {
		if i == most {
			fmt.Fprintf(w, "          … and %d more missing\n", len(m.Missing)-most)
			break
		}
		fmt.Fprintf(w, "          missing: %s\n", n)
	}
	if m.OK() {
		return nil
	}
	return fmt.Errorf("%d media files are damaged and %d missing", len(m.Damaged), len(m.Missing))
}

func readIdentities(path string) ([]backup.Identity, error) {
	if path == "" {
		return nil, nil
	}
	return backup.ReadIdentities(expandHome(path))
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func (app *App) runBackups(cmd *cobra.Command, name string, force bool) error {
	v, err := app.open(false)
	if err != nil {
		return err
	}
	defer v.Close()
	ts, err := backup.Targets(cmd.Context(), v)
	if err != nil {
		return err
	}
	if len(ts) == 0 {
		return errors.New("no backup targets; add one with `chatvault backup add`")
	}
	p := newProgress(app.Err, app.StderrTTY)
	var errs []error
	found := false
	for _, t := range ts {
		if name != "" && t.Name != name {
			continue
		}
		found = true
		r, err := backup.Run(cmd.Context(), v, t, force, func(n string, done, total int64) {
			p.event(pipeline.Event{Stage: pipeline.StageBackup, Item: n, Done: int(done >> 20), Total: int(total >> 20)})
		})
		p.clear()
		if err != nil {
			errs = append(errs, fmt.Errorf("backup %s: %w", t.Name, err))
			if r.File == "" && r.MediaAdded == 0 {
				continue
			}
		}
		printBackups(app.Out, []backup.Result{r})
	}
	if !found {
		return fmt.Errorf("no backup named %q", name)
	}
	return errors.Join(errs...)
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, _ := os.UserHomeDir()
		return home + p[1:]
	}
	return p
}
