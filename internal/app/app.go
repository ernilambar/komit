// Package app implements the komit CLI.
package app

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"

	"charm.land/huh/v2"
	"github.com/spf13/pflag"
)

// maxCount is the most subject candidates -n and count accept.
const maxCount = 2

type options struct {
	dryRun bool
	noPush bool
	push   bool
	all    bool
	model  string
	hint   string
	yes    bool
	count  int
}

// Run executes the CLI and returns its exit code. version is printed by --version.
func Run(version string) int {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		fmt.Fprintln(os.Stderr, "komit requires macOS 15 or later on Apple Silicon")
		return 1
	}

	if len(os.Args) > 1 && os.Args[1] == "status" {
		return runStatus(os.Args[2:])
	}

	// ContinueOnError keeps pflag from exiting 2, outside the exit-code contract.
	pflag.CommandLine.Init(os.Args[0], pflag.ContinueOnError)
	var opts options
	pflag.BoolVarP(&opts.dryRun, "dry-run", "d", false, "print subjects without committing")
	pflag.BoolVar(&opts.noPush, "no-push", false, "commit without pushing (overrides push = true)")
	pflag.BoolVar(&opts.push, "push", false, "push after committing (overrides push = false)")
	pflag.BoolVarP(&opts.all, "all", "a", false, "stage all changes, including untracked files")
	pflag.StringVar(&opts.model, "model", "", "model to use (overrides KOMIT_MODEL)")
	pflag.StringVar(&opts.hint, "hint", "", "extra guidance for the model when writing subjects")
	pflag.BoolVarP(&opts.yes, "yes", "y", false, "commit the first suggestion without prompting")
	pflag.IntVarP(&opts.count, "count", "n", 1, fmt.Sprintf("number of candidates, 1 or %d", maxCount))
	showVersion := pflag.BoolP("version", "V", false, "print version and exit")
	showHelp := pflag.BoolP("help", "h", false, "print help and exit")
	if err := pflag.CommandLine.Parse(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "komit:", err)
		return 1
	}

	if *showHelp {
		fmt.Printf(helpText, usageText(pflag.CommandLine))
		return 0
	}
	if *showVersion {
		fmt.Println(version)
		return 0
	}

	if pflag.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "komit: unexpected argument %q\n", pflag.Arg(0))
		return 1
	}
	if err := validateFlags(opts, pflag.CommandLine.Changed("count"), pflag.CommandLine.Changed("push"), pflag.CommandLine.Changed("no-push")); err != nil {
		fmt.Fprintln(os.Stderr, "komit:", err)
		return 1
	}
	if !opts.dryRun && !opts.yes && !stdinIsTTY() {
		fmt.Fprintln(os.Stderr, "komit: stdin is not a terminal; use -y or --dry-run")
		return 1
	}

	cfg, err := loadConfig()
	if err != nil {
		fmt.Fprintln(os.Stderr, "komit:", err)
		return 1
	}
	count, pushAfter := resolveSettings(cfg, opts,
		pflag.CommandLine.Changed("count"),
		pflag.CommandLine.Changed("push"),
		pflag.CommandLine.Changed("no-push"),
	)
	if w := cfg.exposedWarning(); w != "" {
		fmt.Fprintln(os.Stderr, "komit: warning:", w)
	}
	if w := cfg.keyEnvWarning(); w != "" {
		fmt.Fprintln(os.Stderr, "komit: warning:", w)
	}
	if opts.model != "" {
		cfg.Model = opts.model
	}
	if err := cfg.validate(); err != nil {
		fmt.Fprintln(os.Stderr, "komit:", err)
		return 1
	}

	if err := ensureRepo(); err != nil {
		fmt.Fprintln(os.Stderr, "komit:", err)
		return 1
	}
	if !opts.dryRun && pushAfter {
		if err := checkPush(); err != nil {
			fmt.Fprintln(os.Stderr, "komit:", err)
			return 1
		}
	}
	if opts.all && opts.dryRun {
		cleanup, err := previewAll()
		if err != nil {
			fmt.Fprintln(os.Stderr, "komit:", err)
			return 1
		}
		defer cleanup()
	} else if opts.all {
		if err := stageAll(); err != nil {
			fmt.Fprintln(os.Stderr, "komit:", err)
			return 1
		}
	}
	if err := checkStaged(); err != nil {
		fmt.Fprintln(os.Stderr, "komit:", err)
		return 1
	}

	input, changes, err := buildModelInput()
	if err != nil {
		fmt.Fprintln(os.Stderr, "komit:", err)
		return 1
	}

	var subject string
	if opts.dryRun {
		subjects, err := suggestSubjects(cfg, input, count, nil, opts.hint)
		if err != nil {
			fmt.Fprintln(os.Stderr, "komit:", err)
			return 1
		}
		for i, subject := range subjects {
			fmt.Printf("%d. %s\n", i+1, subject)
		}
		return 0
	}

	if opts.yes {
		// stderr keeps the subject on stdout parseable for scripts.
		renderChanges(os.Stderr, changes, colorOutput(os.Stderr))
		var subjects []string
		if stdoutIsTTY() {
			subjects, err = generateWithSpinner(cfg, input, count, nil, opts.hint)
		} else {
			subjects, err = suggestSubjects(cfg, input, count, nil, opts.hint)
		}
		if errors.Is(err, huh.ErrUserAborted) {
			return 130
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "komit:", err)
			return 1
		}
		subject = subjects[0]
		fmt.Println(subject)
	} else {
		renderChanges(os.Stdout, changes, colorOutput(os.Stdout))
		fmt.Println()
		subject, err = chooseSubject(cfg, input, count, opts.hint)
		if errors.Is(err, huh.ErrUserAborted) {
			return 130
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "komit:", err)
			return 1
		}
	}

	if err := commit(subject); err != nil {
		fmt.Fprintln(os.Stderr, "komit:", err)
		return 1
	}
	printCommitted(subject)
	if !pushAfter {
		return 0
	}
	if err := push(); err != nil {
		fmt.Fprintln(os.Stderr, "komit:", err)
		return 1
	}
	printPushed()
	return 0
}

// printCommitted prints one result line on stderr, with the short hash when it
// can be read. A missing hash never changes the exit code.
func printCommitted(subject string) {
	hash, _ := shortHash()
	color := colorOutput(os.Stderr)
	fmt.Fprintln(os.Stderr, commitResult(hash, subject, color))
}

// printPushed prints one result line on stderr from the branch and its push
// target, read after the push so a newly set upstream is already visible.
func printPushed() {
	branch, _ := currentBranch()
	target, _ := pushTarget()
	color := colorOutput(os.Stderr)
	fmt.Fprintln(os.Stderr, pushResult(branch, target, color))
}

func commitResult(hash, subject string, color bool) string {
	text := "Committed " + subject
	if hash != "" {
		text = "Committed [" + paint(hash, ansiCyan, color) + "] " + subject
	}
	return resultLine(text, color)
}

func pushResult(branch, target string, color bool) string {
	text := "Pushed"
	switch {
	case branch == "":
	case target == "":
		text += " " + branch
	default:
		text += " " + branch + " → " + target
	}
	return resultLine(text, color)
}

func resultLine(text string, color bool) string {
	return paint("✓", ansiGreen, color) + " " + text
}

func validateFlags(opts options, countSet, pushSet, noPushSet bool) error {
	if pushSet && noPushSet {
		return errors.New("--push and --no-push cannot be combined")
	}
	if opts.count < 1 || opts.count > maxCount {
		return fmt.Errorf("-n must be 1 or %d, got %d", maxCount, opts.count)
	}
	if opts.yes && !opts.dryRun && countSet && opts.count > 1 {
		return fmt.Errorf("-y commits a single subject; remove -n or use -n 1")
	}
	return nil
}

// resolveSettings applies flag, then config file, then default precedence.
// -y always commits a single subject, including when count comes from the file;
// with --dry-run it has no effect.
func resolveSettings(cfg config, opts options, countSet, pushSet, noPushSet bool) (count int, push bool) {
	count = cfg.Count
	if countSet {
		count = opts.count
	}
	if opts.yes && !opts.dryRun {
		count = 1
	}
	switch {
	case pushSet:
		push = opts.push
	case noPushSet:
		push = !opts.noPush
	default:
		push = cfg.Push
	}
	return count, push
}

// helpText wraps the flag list, filled in for %s.
const helpText = `A CLI that writes your commit subject with an AI model, then commits and pushes.

Usage:
  komit [flags]
  komit status

Flags:
%s
komit pushes after every commit by default; use --no-push to commit only.
`

// usageText renders fs flag help without the "[=true|false]" suffix that pflag
// appends to boolean flags; a bare flag already means true.
func usageText(fs *pflag.FlagSet) string {
	var names, usages []string
	width := 0
	for _, line := range strings.Split(strings.TrimSuffix(fs.FlagUsages(), "\n"), "\n") {
		line = strings.ReplaceAll(line, "[=true|false]", "")
		body := strings.TrimLeft(line, " ")
		name, usage := line[:len(line)-len(body)], body
		if i := strings.Index(body, "   "); i >= 0 {
			name, usage = name+body[:i], strings.TrimSpace(body[i:])
		}
		width = max(width, len(name))
		names = append(names, name)
		usages = append(usages, usage)
	}

	var b strings.Builder
	for i, name := range names {
		b.WriteString(name)
		b.WriteString(strings.Repeat(" ", width-len(name)+2))
		b.WriteString(usages[i])
		b.WriteString("\n")
	}
	return b.String()
}
