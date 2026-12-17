package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"runtime"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/soundadam/chatvault/internal/vault"
	"github.com/soundadam/chatvault/internal/view"
)

type doctorFlags struct {
	deep, verifyMedia, json, redact, rebuild bool
	salvage                                  string
}

func (app *App) newDoctorCommand() *cobra.Command {
	var f doctorFlags
	cmd := &cobra.Command{
		Use:   "doctor",
		Short: "Check the vault's health; rebuild derived data or salvage a damaged vault",
		Long: `doctor checks the vault without writing to it: where it lives (a cloud-sync
folder risks corrupting a live SQLite database), SQLite integrity and foreign
keys, the schema version and read-only views, whether the derived data (chat
summaries, parsed messages, search index) matches the messages, archived media
files, the write-ahead log, safety snapshots and backup targets. Each check is
ok, warn or FAIL, with what to do next; any FAIL makes it exit non-zero.

--redact prints the same results without any path, account, chat or message:
OS, version, schema, statuses and totals, ready to paste into a bug report.

Two flags repair. --rebuild-derived keeps a snapshot in <vault>/.migrations,
then recomputes chat summaries, parsed messages and the search index from the
messages themselves; messages, contacts, attachments and your settings are
never touched. --salvage <dir> copies every row and media file that can still
be read from a damaged vault into a new vault at <dir> (which must be empty or
not exist) and leaves the damaged one as it is.`,
		Example: `  chatvault doctor
  chatvault doctor --deep --verify-media
  chatvault doctor --redact
  chatvault doctor --rebuild-derived
  chatvault doctor --salvage ~/ChatVault-salvaged`,
		GroupID: groupSetup,
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return app.doctor(cmd.Context(), f)
		},
	}
	cmd.Flags().BoolVar(&f.deep, "deep", false, "run the full SQLite integrity_check instead of quick_check")
	cmd.Flags().BoolVar(&f.verifyMedia, "verify-media", false, "also hash every archived media file and compare it with its SHA-256")
	cmd.Flags().BoolVar(&f.json, "json", false, "print the report as JSON")
	cmd.Flags().BoolVar(&f.redact, "redact", false, "print a privacy-safe summary for a bug report (no paths, accounts, chats or messages)")
	cmd.Flags().BoolVar(&f.rebuild, "rebuild-derived", false, "snapshot the vault, then rebuild chat summaries, parsed messages and the search index")
	cmd.Flags().StringVar(&f.salvage, "salvage", "", "copy what is still readable into a new vault at `dir` (empty or new)")
	cmd.MarkFlagsMutuallyExclusive("rebuild-derived", "salvage")
	cmd.MarkFlagsMutuallyExclusive("redact", "salvage")
	return cmd
}

func (app *App) doctor(ctx context.Context, f doctorFlags) error {
	if f.salvage != "" {
		return app.doctorSalvage(ctx, f)
	}
	if !vault.Exists(app.VaultDir) {
		return fmt.Errorf("%s: %w", app.VaultDir, vault.ErrNoVault)
	}
	opt := vault.DoctorOptions{Deep: f.deep, VerifyMedia: f.verifyMedia}
	var (
		rep     *vault.DoctorReport
		rebuilt *vault.RebuildReport
	)
	if f.rebuild {
		v, err := app.open(false)
		if err != nil {
			return err
		}
		defer v.Close()
		stage := ""
		rebuilt, err = v.RebuildDerived(ctx, func(s string, _, _ int) {
			if s != stage && !f.json {
				stage = s
				fmt.Fprintf(app.Err, "rebuilding %s...\n", s)
			}
		})
		if err != nil {
			if rebuilt != nil && rebuilt.Snapshot != "" {
				return fmt.Errorf("%w\nthe vault as it was before is in %s", err, rebuilt.Snapshot)
			}
			return err
		}
		if rep, err = v.Doctor(ctx, opt); err != nil {
			return err
		}
	} else {
		v, err := vault.OpenReadOnly(app.VaultDir)
		var tooNew *vault.SchemaTooNewError
		switch {
		case errors.As(err, &tooNew):
			return err
		case err != nil:
			// Too damaged to open: that is the report.
			rep = unreadableReport(app.VaultDir, err)
		default:
			defer v.Close()
			if rep, err = v.Doctor(ctx, opt); err != nil {
				return err
			}
		}
	}

	switch {
	case f.redact && f.json:
		if err := writeJSON(app.Out, app.redactedDoctor(rep)); err != nil {
			return err
		}
	case f.redact:
		app.printRedactedDoctor(app.Out, rep)
	case f.json:
		out := struct {
			Vault   string               `json:"vault"`
			Status  vault.CheckStatus    `json:"status"`
			Rebuilt *vault.RebuildReport `json:"rebuilt,omitempty"`
			*vault.DoctorReport
		}{app.VaultDir, rep.Worst(), rebuilt, rep}
		if err := writeJSON(app.Out, out); err != nil {
			return err
		}
	default:
		if rebuilt != nil {
			fmt.Fprintf(app.Out, "rebuilt  %d chat summar%s, %d parsed message%s, %d indexed for search\n",
				rebuilt.Chats, pluralY(rebuilt.Chats), rebuilt.Parsed, view.Plural(rebuilt.Parsed), rebuilt.Indexed)
			fmt.Fprintf(app.Out, "snapshot %s\n\n", rebuilt.Snapshot)
		}
		printDoctor(app.Out, app.VaultDir, rep)
	}
	if n := countStatus(rep, vault.CheckFail); n > 0 {
		return fmt.Errorf("doctor found %d failing check%s", n, view.Plural(n))
	}
	return nil
}

// unreadableReport is the report for a vault SQLite cannot even open.
func unreadableReport(dir string, err error) *vault.DoctorReport {
	rep := &vault.DoctorReport{Known: vault.SchemaVersion(), CloudSync: vault.CloudSyncProvider(dir)}
	if rep.CloudSync != "" {
		rep.Checks = append(rep.Checks, vault.DoctorCheck{ID: "cloud-sync", Name: "vault location", Status: vault.CheckWarn,
			Detail: "the vault is inside a " + rep.CloudSync + " folder",
			Hint:   "move it to a local, unsynced folder and use `chatvault backup` for cloud copies"})
	}
	rep.Checks = append(rep.Checks, vault.DoctorCheck{ID: "integrity", Name: "database integrity", Status: vault.CheckFail,
		Detail: "cannot open the database: " + err.Error(),
		Hint: "copy what is readable into a fresh vault with `chatvault doctor --salvage <new dir>`, " +
			"or restore from a backup (`chatvault backup restore`) or a snapshot in " + vault.MigrationsDirName + "/"})
	return rep
}

func countStatus(rep *vault.DoctorReport, s vault.CheckStatus) int {
	n := 0
	for _, c := range rep.Checks {
		if c.Status == s {
			n++
		}
	}
	return n
}

func statusWord(s vault.CheckStatus) string {
	if s == vault.CheckFail {
		return "FAIL"
	}
	return string(s)
}

func printDoctor(w io.Writer, dir string, rep *vault.DoctorReport) {
	fmt.Fprintf(w, "vault    %s (schema %d", dir, rep.Schema)
	if rep.Schema != rep.Known {
		fmt.Fprintf(w, ", this chatvault: %d", rep.Known)
	}
	fmt.Fprintln(w, ")")
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	for _, c := range rep.Checks {
		fmt.Fprintf(tw, "%s\t%s\t%s\n", statusWord(c.Status), c.Name, c.Detail)
		if c.Hint != "" && c.Status != vault.CheckOK {
			fmt.Fprintf(tw, "\t\tnext: %s\n", c.Hint)
		}
	}
	tw.Flush()
	warn, fail := countStatus(rep, vault.CheckWarn), countStatus(rep, vault.CheckFail)
	switch {
	case fail > 0:
		fmt.Fprintf(w, "\n%d failing, %d warning%s\n", fail, warn, view.Plural(warn))
	case warn > 0:
		fmt.Fprintf(w, "\nhealthy, %d warning%s\n", warn, view.Plural(warn))
	default:
		fmt.Fprintln(w, "\nhealthy")
	}
}

// redactedDoctor is the bug-report view of a report: only this build, the
// schema, check statuses and aggregate counts. It never carries a path, an
// account, a chat, a name, a message, a check's detail text or a key.
type redactedDoctor struct {
	OS        string            `json:"os"`
	Arch      string            `json:"arch"`
	Version   string            `json:"chatvault_version"`
	Schema    int               `json:"schema"`
	Known     int               `json:"known_schema"`
	CloudSync bool              `json:"cloud_sync_folder"`
	Status    vault.CheckStatus `json:"status"`
	Checks    []redactedCheck   `json:"checks"`
	Counts    map[string]int64  `json:"counts"`

	order []string // Counts' keys, in print order
}

type redactedCheck struct {
	ID     string            `json:"id"`
	Status vault.CheckStatus `json:"status"`
}

func (app *App) redactedDoctor(rep *vault.DoctorReport) redactedDoctor {
	version := app.Identity.Version
	if version == "" {
		version = "unknown"
	}
	c := rep.Counts
	r := redactedDoctor{
		OS: runtime.GOOS, Arch: runtime.GOARCH, Version: version,
		Schema: rep.Schema, Known: rep.Known, CloudSync: rep.CloudSync != "",
		Status: rep.Worst(), Counts: map[string]int64{},
	}
	for _, ch := range rep.Checks {
		r.Checks = append(r.Checks, redactedCheck{ID: ch.ID, Status: ch.Status})
	}
	add := func(k string, n int64) {
		r.Counts[k] = n
		r.order = append(r.order, k)
	}
	add("sources", int64(c.Sources))
	add("chats", int64(c.Chats))
	add("messages", int64(c.Messages))
	add("revisions", int64(c.Revisions))
	add("contacts", int64(c.Contacts))
	add("attachments", int64(c.Attachments))
	add("media_stored", int64(c.MediaStored))
	add("media_missing_files", int64(c.MediaMissingFiles))
	add("media_bad_hash", int64(c.MediaBadHash))
	add("media_orphans", int64(c.MediaOrphans))
	add("chat_mismatches", int64(c.ChatMismatches))
	add("unparsed_messages", int64(c.UnparsedMessages))
	add("outdated_parsed", int64(c.OutdatedParsed))
	add("foreign_key_errors", int64(c.ForeignKeyErrors))
	add("migration_snapshots", int64(c.MigrationSnapshots))
	add("backup_targets", int64(c.BackupTargets))
	add("db_bytes", c.DBBytes)
	add("wal_bytes", c.WALBytes)
	return r
}

func (app *App) printRedactedDoctor(w io.Writer, rep *vault.DoctorReport) {
	r := app.redactedDoctor(rep)
	yes := map[bool]string{true: "yes", false: "no"}
	fmt.Fprintln(w, "```")
	fmt.Fprintln(w, "chatvault doctor --redact")
	fmt.Fprintf(w, "os:          %s/%s\n", r.OS, r.Arch)
	fmt.Fprintf(w, "chatvault:   %s\n", r.Version)
	fmt.Fprintf(w, "schema:      %d (this build: %d)\n", r.Schema, r.Known)
	fmt.Fprintf(w, "cloud sync:  %s\n", yes[r.CloudSync])
	fmt.Fprintf(w, "status:      %s\n", statusWord(r.Status))
	checks := make([]string, len(r.Checks))
	for i, c := range r.Checks {
		checks[i] = c.ID + "=" + statusWord(c.Status)
	}
	fmt.Fprintf(w, "checks:      %s\n", strings.Join(checks, " "))
	counts := make([]string, len(r.order))
	for i, k := range r.order {
		counts[i] = fmt.Sprintf("%s=%d", k, r.Counts[k])
	}
	fmt.Fprintf(w, "counts:      %s\n", strings.Join(counts, " "))
	fmt.Fprintln(w, "```")
}

func (app *App) doctorSalvage(ctx context.Context, f doctorFlags) error {
	rep, err := vault.Salvage(ctx, app.VaultDir, f.salvage)
	if rep == nil {
		return err
	}
	if f.json {
		out := struct {
			From string `json:"from"`
			To   string `json:"to"`
			*vault.SalvageReport
			Error string `json:"error,omitempty"`
		}{From: app.VaultDir, To: f.salvage, SalvageReport: rep}
		if err != nil {
			out.Error = err.Error()
		}
		if werr := writeJSON(app.Out, out); werr != nil {
			return werr
		}
		return err
	}
	tw := tabwriter.NewWriter(app.Out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "table\tcopied\tskipped\tunreadable\tnote")
	var copied, lost int
	for _, t := range rep.Tables {
		note := ""
		switch {
		case t.Missing:
			note = "not in this vault's schema"
		case t.Error != "":
			note = t.Error
		case t.Remapped > 0:
			note = fmt.Sprintf("%d filed under a salvage run", t.Remapped)
		}
		copied += t.Copied
		lost += t.Skipped + t.Unreadable
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%s\n", t.Name, t.Copied, t.Skipped, t.Unreadable, note)
	}
	tw.Flush()
	fmt.Fprintf(app.Out, "media    %d file%s (%s) copied, %d skipped\n",
		rep.MediaFiles, view.Plural(rep.MediaFiles), view.HumanSize(rep.MediaBytes), rep.MediaSkip)
	fmt.Fprintf(app.Out, "rebuilt  %d chat summar%s, %d parsed message%s\n",
		rep.Chats, pluralY(rep.Chats), rep.Parsed, view.Plural(rep.Parsed))
	if err != nil {
		return fmt.Errorf("salvage stopped: %w", err)
	}
	fmt.Fprintf(app.Out, "salvaged %d row%s into %s (%d skipped or unreadable); the damaged vault was not changed\n",
		copied, view.Plural(copied), f.salvage, lost)
	fmt.Fprintf(app.Out, "next: check it with `chatvault --vault %s doctor`, then use it in place of the old one\n", f.salvage)
	return nil
}

func pluralY(n int) string {
	if n == 1 {
		return "y"
	}
	return "ies"
}

func writeJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}
