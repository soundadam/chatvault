package tui

import (
	"context"
	"errors"
	"io"
	"os"

	tea "charm.land/bubbletea/v2"
	appkit "github.com/soundadam/appkit/go"

	"github.com/soundadam/chatvault/internal/vault"
)

// Config is everything the interactive screen needs from its caller. It
// never sees the command line itself.
type Config struct {
	// Identity names the program and its version, for the title bar, the
	// update check and the sync runs it records.
	Identity appkit.App

	In  io.Reader
	Out io.Writer
	Err io.Writer

	// Lang is an explicit language choice (--lang), en or zh; empty leaves
	// it to $CHATVAULT_LANG, the saved choice, then the locale.
	Lang string
	// Getenv reads the environment; nil is os.Getenv.
	Getenv func(string) string

	// RunSetup suspends the screen, sets accountID of platform up on the
	// terminal and reports back with a SetupFinishedMsg. ctx carries the
	// screen's language (LangFromContext). Nil means there is no terminal
	// to do it on, and the screen says so.
	RunSetup func(ctx context.Context, platform, accountID string) tea.Cmd
}

// getenv is os.Getenv unless the Config was given another (tests).
func (cfg Config) getenv(k string) string {
	if cfg.Getenv != nil {
		return cfg.Getenv(k)
	}
	return os.Getenv(k)
}

// Run runs the workspace on the vault until the user quits. The language is
// cfg.Lang, else $CHATVAULT_LANG, else the one saved with L, else the system
// locale. The hints are $CHATVAULT_UI_HINTS, else the ones saved with I, else
// quiet. d on onboarding ends the workspace program and runs the demo in one
// of its own; q there comes back to a fresh workspace (see tui_demo.go).
func Run(ctx context.Context, cfg Config, v *vault.Vault) error {
	saved, has, _ := v.UIPref(ctx, vault.UILang)
	lang, _ := resolveUILang(cfg.Lang, cfg.getenv, saved, has)
	savedHints, hasHints, _ := v.UIPref(ctx, vault.UIHints)
	detailed := resolveUIHints(cfg.getenv, savedHints, hasHints)
	for {
		m := newUIModel(ctx, cfg, v)
		m.setLoc(newLoc(lang))
		m.detailed = detailed
		if err := runProgram(ctx, cfg, m); err != nil || m.next != nextDemo || ctx.Err() != nil {
			return err
		}
		detailed = m.detailed
		got, back, err := runDemo(ctx, cfg, DemoOptions{lang: m.loc.code(), back: true})
		if got != m.loc.code() {
			// L in the demo: the choice is the user's, so keep it.
			_ = v.SetUIPref(ctx, vault.UILang, got)
		}
		if err != nil || !back {
			return err
		}
		lang = got
	}
}

// runProgram runs one interactive program over m until it quits.
func runProgram(ctx context.Context, cfg Config, m *uiModel) error {
	_, err := tea.NewProgram(m, tea.WithContext(ctx), tea.WithInput(cfg.In), tea.WithOutput(cfg.Out)).Run()
	if errors.Is(err, tea.ErrProgramKilled) && ctx.Err() != nil {
		return nil
	}
	return err
}

// setLoc sets the screen's language.
func (m *uiModel) setLoc(l loc) {
	m.loc = l
	m.relabel()
}
