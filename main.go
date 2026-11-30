package main

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"

	"charm.land/huh/v2"
	"github.com/spf13/pflag"
)

// version is the build version, overridable at release time via
// -ldflags "-X main.version=vX.Y.Z".
var version = "dev"

type options struct {
	dryRun bool
	noPush bool
	all    bool
	model  string
	yes    bool
	count  int
}

func main() {
	os.Exit(run())
}

func run() int {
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
	pflag.BoolVar(&opts.noPush, "no-push", false, "commit without pushing")
	pflag.BoolVarP(&opts.all, "all", "a", false, "stage all changes, including untracked files")
	pflag.StringVar(&opts.model, "model", "", "model to use (overrides KOMIT_MODEL)")
	pflag.BoolVarP(&opts.yes, "yes", "y", false, "commit the first suggestion without prompting")
	pflag.IntVarP(&opts.count, "count", "n", 2, "number of subject candidates (1-5)")
	showVersion := pflag.BoolP("version", "V", false, "print version and exit")
	showHelp := pflag.BoolP("help", "h", false, "print help and exit")
	if err := pflag.CommandLine.Parse(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "komit:", err)
		return 1
	}

	if *showHelp {
		fmt.Fprintf(os.Stdout, "Usage of %s:\n%s", os.Args[0], usageText(pflag.CommandLine))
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
	if err := validateFlags(opts, pflag.CommandLine.Changed("count")); err != nil {
		fmt.Fprintln(os.Stderr, "komit:", err)
		return 1
	}
	if opts.yes {
		opts.count = 1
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
	if w := cfg.exposedWarning(); w != "" {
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
	if !opts.dryRun && !opts.noPush {
		if _, err := currentBranch(); err != nil {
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

	input, err := buildModelInput()
	if err != nil {
		fmt.Fprintln(os.Stderr, "komit:", err)
		return 1
	}

	var subject string
	if opts.dryRun || opts.yes {
		subjects, err := suggestSubjects(cfg, input, opts.count, nil)
		if err != nil {
			fmt.Fprintln(os.Stderr, "komit:", err)
			return 1
		}
		if opts.dryRun {
			for i, subject := range subjects {
				fmt.Printf("%d. %s\n", i+1, subject)
			}
			return 0
		}
		subject = subjects[0]
		fmt.Println(subject)
	} else {
		subject, err = chooseSubject(cfg, input, opts.count)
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
	if opts.noPush {
		return 0
	}
	if err := push(); err != nil {
		fmt.Fprintln(os.Stderr, "komit:", err)
		return 1
	}
	return 0
}

func validateFlags(opts options, countSet bool) error {
	if opts.count < 1 || opts.count > 5 {
		return fmt.Errorf("-n must be between 1 and 5, got %d", opts.count)
	}
	if opts.yes && countSet && opts.count > 1 {
		return fmt.Errorf("-y commits a single subject; remove -n or use -n 1")
	}
	return nil
}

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
