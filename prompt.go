package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/huh/v2"
	"charm.land/huh/v2/spinner"
	"github.com/charmbracelet/x/term"
)

const (
	pickRegenerate = -1
	pickWriteOwn   = -2
)

func stdinIsTTY() bool {
	return isTTY(os.Stdin)
}

func stdoutIsTTY() bool {
	return isTTY(os.Stdout)
}

func isTTY(f *os.File) bool {
	return term.IsTerminal(f.Fd())
}

const (
	maxSummaryLines = 10
	maxSummaryPath  = 40
)

const (
	ansiReset  = "\x1b[0m"
	ansiRed    = "\x1b[31m"
	ansiGreen  = "\x1b[32m"
	ansiYellow = "\x1b[33m"
	ansiCyan   = "\x1b[36m"
)

// colorOutput reports whether f can take ANSI styling.
func colorOutput(f *os.File) bool {
	return isTTY(f) && os.Getenv("NO_COLOR") == ""
}

// renderChanges prints the staged change totals and one row per file. Rows are
// capped, but the header always counts and totals every staged file.
func renderChanges(w io.Writer, changes []stagedChange, color bool) {
	if len(changes) == 0 {
		return
	}

	added, deleted := 0, 0
	paths := make([]string, len(changes))
	for i, change := range changes {
		paths[i] = summaryPath(change)
		if !change.Binary {
			added += change.Added
			deleted += change.Deleted
		}
	}

	shown := min(len(changes), maxSummaryLines)
	_, _ = fmt.Fprintf(w, "%d %s · %s %s\n\n",
		len(changes), plural(len(changes), "file"),
		paint(fmt.Sprintf("+%d", added), ansiGreen, color),
		paint(fmt.Sprintf("−%d", deleted), ansiRed, color),
	)
	for i := range shown {
		change := changes[i]
		status := "?"
		if change.Status != "" {
			status = change.Status[:1]
		}
		_, _ = fmt.Fprintln(w, "  "+paint(status, statusStyle(change.Status), color)+"  "+paths[i])
	}
	if more := len(changes) - shown; more > 0 {
		_, _ = fmt.Fprintf(w, "  … and %d more %s\n", more, plural(more, "file"))
	}
}

// summaryPath shows a rename or copy as one old-to-new value.
func summaryPath(change stagedChange) string {
	path := change.Path
	if change.OldPath != "" {
		path = change.OldPath + " → " + change.Path
	}
	return shortenPath(path, maxSummaryPath)
}

// shortenPath middle-truncates s to limit runes.
func shortenPath(s string, limit int) string {
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	if limit <= 0 {
		return ""
	}
	if limit == 1 {
		return "…"
	}
	keep := limit - 1
	head := (keep + 1) / 2
	tail := keep - head
	return string(runes[:head]) + "…" + string(runes[len(runes)-tail:])
}

func statusStyle(status string) string {
	if status == "" {
		return ""
	}
	switch status[0] {
	case 'A':
		return ansiGreen
	case 'M':
		return ansiYellow
	case 'D':
		return ansiRed
	case 'R', 'C':
		return ansiCyan
	default:
		return ""
	}
}

func paint(s, style string, color bool) string {
	if !color || style == "" {
		return s
	}
	return style + s + ansiReset
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

// fallbackToWriteOwn reports whether a failed generation should offer manual
// entry instead of ending the run. Cancellation still ends the run.
func fallbackToWriteOwn(err error) bool {
	return err != nil && !errors.Is(err, huh.ErrUserAborted)
}

// chooseSubject runs the interactive selection loop and returns the subject to
// commit. It returns huh.ErrUserAborted when the user cancels.
func chooseSubject(cfg config, input string, n int, hint string) (string, error) {
	subjects, err := generateWithSpinner(cfg, input, n, nil, hint)
	writeOwn := fallbackToWriteOwn(err)
	if err != nil && !writeOwn {
		return "", err
	}
	// rejected collects every list the user regenerated away from.
	var rejected []string
	var notice string
	if writeOwn {
		notice = capitalize(err.Error())
	}

	for {
		var prefill string
		if !writeOwn {
			pick, edit, err := selectSubject(subjects, notice)
			notice = ""
			if err != nil {
				return "", err
			}
			switch pick {
			case pickRegenerate:
				// A failed regenerate keeps the current list and says why.
				avoid := append(rejected, subjects...)
				fresh, err := generateWithSpinner(cfg, input, n, avoid, hint)
				switch {
				case errors.Is(err, huh.ErrUserAborted):
					return "", err
				case err != nil:
					notice = "Regenerate failed: " + err.Error()
				default:
					rejected = avoid
					subjects = fresh
				}
				continue
			case pickWriteOwn:
				prefill = edit
			default:
				return subjects[pick], nil
			}
		}
		writeOwn = false

		subject, err := inputSubject(prefill, notice)
		notice = ""
		if err != nil {
			return "", err
		}
		if subject != "" {
			return subject, nil
		}
	}
}

// generateWithSpinner runs suggestSubjects behind a spinner. Ctrl+C returns
// huh.ErrUserAborted.
func generateWithSpinner(cfg config, input string, n int, rejected []string, hint string) ([]string, error) {
	var subjects []string
	err := spinner.New().
		Title(" Generating subjects…").
		ActionWithErr(func(context.Context) error {
			var err error
			subjects, err = suggestSubjects(cfg, input, n, rejected, hint)
			return err
		}).
		Run()
	if errors.Is(err, tea.ErrInterrupted) {
		return nil, huh.ErrUserAborted
	}
	return subjects, err
}

// selectSubject shows the subject list. Pressing e returns pickWriteOwn with the
// highlighted suggestion (empty for the other rows) to edit; r regenerates.
func selectSubject(subjects []string, notice string) (int, string, error) {
	options := make([]huh.Option[int], 0, len(subjects)+2)
	for i, s := range subjects {
		options = append(options, huh.NewOption(s, i))
	}
	options = append(options,
		huh.NewOption("↻ Regenerate", pickRegenerate),
		huh.NewOption("✎ Write my own", pickWriteOwn),
	)

	var pick int
	var edit string
	field := huh.NewSelect[int]().
		Title("Commit subject").
		Description(withNotice(notice, "e edit · r regenerate")).
		Options(options...).
		Value(&pick)
	filter := func(_ tea.Model, msg tea.Msg) tea.Msg {
		k, ok := msg.(tea.KeyPressMsg)
		if !ok {
			return msg
		}
		switch k.String() {
		case "e":
			pick = pickWriteOwn
			if i, ok := field.Hovered(); ok && i >= 0 {
				edit = subjects[i]
			}
		case "r":
			pick = pickRegenerate
		default:
			return msg
		}
		return tea.QuitMsg{}
	}
	if err := runField(field, tea.WithFilter(filter)); err != nil {
		return 0, "", err
	}
	return pick, edit, nil
}

// inputSubject prompts for a custom subject, starting from initial. An empty
// result means the user wants to go back to the list.
func inputSubject(initial, notice string) (string, error) {
	value := initial
	field := huh.NewInput().
		Title("Commit subject").
		Description(withNotice(notice, "Submit empty to go back")).
		Value(&value).
		Validate(func(s string) error {
			if strings.TrimSpace(s) == "" {
				return nil
			}
			_, err := cleanInput(s)
			return err
		})
	if err := runField(field); err != nil {
		return "", err
	}
	if strings.TrimSpace(value) == "" {
		return "", nil
	}
	subject, _ := cleanInput(value)
	return subject, nil
}

// withNotice puts a one-off notice above the usual hint.
func withNotice(notice, hint string) string {
	if notice == "" {
		return hint
	}
	return notice + "\n" + hint
}

func runField(field huh.Field, opts ...tea.ProgramOption) error {
	keymap := huh.NewDefaultKeyMap()
	keymap.Quit = key.NewBinding(key.WithKeys("ctrl+c", "esc"))
	// Filtering would make Esc ambiguous; the list is short enough without it.
	keymap.Select.Filter = key.NewBinding()
	return huh.NewForm(huh.NewGroup(field)).WithKeyMap(keymap).WithProgramOptions(opts...).Run()
}
