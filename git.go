package main

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"strings"
	"unicode/utf8"
)

const (
	maxDiffBytes        = 8 * 1024
	diffTruncatedMarker = "\n[diff truncated]\n"
	// fileTruncatedMarker follows a file section whose hunks were cut short.
	fileTruncatedMarker = "\n[file diff truncated]\n"
	// maxFileLines bounds the staged file list, which would otherwise grow
	// with the commit and bypass the diff cap.
	maxFileLines = 50
)

// diffPathspecs cover the whole repo even when komit runs from a subdirectory.
var diffPathspecs = []string{
	":/",
	":(top,exclude)*.lock",
	":(top,exclude)package-lock.json",
	":(top,exclude)go.sum",
	":(top,exclude)*.min.*",
	":(top,exclude)*.map",
	":(top,exclude)*.svg",
	":(top,exclude,glob)**/dist/**",
	":(top,exclude,glob)**/vendor/**",
	":(top,exclude,glob)**/__snapshots__/**",
}

var (
	errNotRepo       = errors.New("not a git repository")
	errNothingStaged = errors.New("nothing staged — stage changes or pass -a")
	errDetached      = errors.New("detached HEAD — check out a branch or pass --no-push")
)

// gitOutput runs a git command and returns its stdout. stderr is included in
// the error when git exits non-zero.
func gitOutput(args ...string) (string, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.Command("git", args...)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return stdout.String(), errors.New(msg)
	}
	return stdout.String(), nil
}

func ensureRepo() error {
	out, err := gitOutput("rev-parse", "--is-inside-work-tree")
	if err != nil || strings.TrimSpace(out) != "true" {
		return errNotRepo
	}
	return nil
}

func stageAll() error {
	if _, err := gitOutput("add", "-A"); err != nil {
		return fmt.Errorf("git add -A: %w", err)
	}
	return nil
}

// previewAll stages all changes into a temporary copy of the index and points
// every later git call at it, so a dry run never changes the real index. The
// returned cleanup removes the copy.
func previewAll() (cleanup func(), err error) {
	out, err := gitOutput("rev-parse", "--git-path", "index")
	if err != nil {
		return nil, fmt.Errorf("git rev-parse --git-path index: %w", err)
	}
	index, err := os.ReadFile(strings.TrimSpace(out))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	// $TMPDIR, not .git: a copy left behind by Ctrl+C must not litter the repo.
	tmp, err := os.CreateTemp("", "komit-index-*")
	if err != nil {
		return nil, err
	}
	cleanup = func() { _ = os.Remove(tmp.Name()) }
	_, err = tmp.Write(index)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil && len(index) == 0 {
		// git rejects an empty index file; let it create one from scratch.
		err = os.Remove(tmp.Name())
	}
	if err == nil {
		err = os.Setenv("GIT_INDEX_FILE", tmp.Name())
	}
	if err == nil {
		err = stageAll()
	}
	if err != nil {
		cleanup()
		return nil, err
	}
	return cleanup, nil
}

func checkStaged() error {
	var stderr bytes.Buffer
	cmd := exec.Command("git", "diff", "--cached", "--quiet")
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err == nil {
		return errNothingStaged
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return fmt.Errorf("git diff --cached --quiet: %w", err)
	}
	if exitErr.ExitCode() == 1 {
		return nil
	}
	msg := strings.TrimSpace(stderr.String())
	if msg == "" {
		msg = err.Error()
	}
	return fmt.Errorf("git diff --cached --quiet: %s", msg)
}

// stagedShortstat returns git's one-line summary of the staged diff, e.g.
// "3 files changed, 10 insertions(+), 2 deletions(-)".
func stagedShortstat() (string, error) {
	out, err := gitOutput("diff", "--cached", "--shortstat")
	if err != nil {
		return "", fmt.Errorf("git diff --cached --shortstat: %w", err)
	}
	return strings.TrimSpace(out), nil
}

// stagedFiles lists staged paths with their A/M/D/R status, which tells the
// model directly whether a file was added, changed, removed or renamed.
func stagedFiles() (string, error) {
	out, err := gitOutput("diff", "--cached", "--name-status")
	if err != nil {
		return "", fmt.Errorf("git diff --cached --name-status: %w", err)
	}
	return capFiles(out), nil
}

// capFiles keeps the first maxFileLines lines of out and counts the rest.
func capFiles(out string) string {
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) <= maxFileLines {
		return out
	}
	more := len(lines) - maxFileLines
	return strings.Join(lines[:maxFileLines], "\n") + fmt.Sprintf("\n… and %d more files\n", more)
}

func stagedDiff() (string, error) {
	// One context line leaves more of the budget for the changes themselves.
	// --no-color: color.ui=always would hide the "diff --git" lines capDiff splits on.
	args := append([]string{"diff", "--cached", "--no-ext-diff", "--no-color", "-U1", "--"}, diffPathspecs...)
	out, err := gitOutput(args...)
	if err != nil {
		return "", fmt.Errorf("git diff --cached: %w", err)
	}
	return capDiff(out), nil
}

// capDiff keeps out within maxDiffBytes while giving every file its header and
// an equal share of hunk content, so a large early file cannot hide the files
// after it. When even the headers do not fit, out is cut as before.
func capDiff(out string) string {
	if len(out) <= maxDiffBytes {
		return out
	}

	preamble, sections := splitDiffSections(out)
	headers := make([]string, len(sections))
	bodies := make([]string, len(sections))
	fixed := len(preamble)
	for i, section := range sections {
		headers[i], bodies[i] = splitDiffSection(section)
		fixed += len(headers[i])
	}
	if len(sections) == 0 || fixed >= maxDiffBytes {
		return truncateUTF8(out, maxDiffBytes) + diffTruncatedMarker
	}

	quota := allocateDiff(len(sections), bodies, maxDiffBytes-fixed)

	var b strings.Builder
	b.Grow(maxDiffBytes + len(fileTruncatedMarker)*len(sections))
	b.WriteString(preamble)
	for i := range sections {
		b.WriteString(headers[i])
		if len(bodies[i]) > quota[i] {
			b.WriteString(cutLines(bodies[i], quota[i]))
			b.WriteString(fileTruncatedMarker)
			continue
		}
		b.WriteString(bodies[i])
	}
	return b.String()
}

// splitDiffSections splits diff output into the text before the first file and
// one section per file, each starting at its "diff --git" line.
func splitDiffSections(out string) (preamble string, sections []string) {
	var starts []int
	for off := 0; off < len(out); {
		end := strings.IndexByte(out[off:], '\n')
		if end < 0 {
			end = len(out)
		} else {
			end += off + 1
		}
		if strings.HasPrefix(out[off:], "diff --git ") {
			starts = append(starts, off)
		}
		off = end
	}
	if len(starts) == 0 {
		return out, nil
	}
	preamble = out[:starts[0]]
	for i, start := range starts {
		end := len(out)
		if i+1 < len(starts) {
			end = starts[i+1]
		}
		sections = append(sections, out[start:end])
	}
	return preamble, sections
}

// splitDiffSection splits a file section into its header and its hunks. Binary
// payloads count as body so they can be cut.
func splitDiffSection(section string) (header, body string) {
	for off := 0; off < len(section); {
		end := strings.IndexByte(section[off:], '\n')
		var line string
		if end < 0 {
			line = section[off:]
		} else {
			line = section[off : off+end+1]
		}
		if strings.HasPrefix(line, "@@") || strings.HasPrefix(line, "GIT binary patch") {
			return section[:off], section[off:]
		}
		if end < 0 {
			break
		}
		off += end + 1
	}
	return section, ""
}

// allocateDiff shares budget bytes between bodies, splitting it evenly and
// handing what shorter files leave unused to the longer ones.
func allocateDiff(n int, bodies []string, budget int) []int {
	quota := make([]int, n)
	active := make([]int, 0, n)
	for i := range bodies {
		active = append(active, i)
	}
	for len(active) > 0 {
		share := budget / len(active)
		if share == 0 {
			break
		}
		next := active[:0]
		for _, i := range active {
			if len(bodies[i]) <= share {
				quota[i] = len(bodies[i])
				budget -= len(bodies[i])
				continue
			}
			next = append(next, i)
		}
		if len(next) == len(active) {
			for _, i := range next {
				quota[i] = share
			}
			break
		}
		active = next
	}
	return quota
}

// cutLines returns the longest prefix of s ending on a line boundary that is at
// most limit bytes long. A single line too long for the limit keeps a rune-safe
// prefix instead of nothing.
func cutLines(s string, limit int) string {
	if limit >= len(s) {
		return s
	}
	if limit <= 0 {
		return ""
	}
	if i := strings.LastIndexByte(s[:limit], '\n'); i >= 0 {
		return s[:i+1]
	}
	return truncateUTF8(s, limit)
}

// buildModelInput assembles the staged file list and the filtered, size-capped
// diff sent to the model. It also returns the file list for display.
func buildModelInput() (string, string, error) {
	files, err := stagedFiles()
	if err != nil {
		return "", "", err
	}
	diff, err := stagedDiff()
	if err != nil {
		return "", "", err
	}

	var b strings.Builder
	b.WriteString("Staged files (A added, M modified, D deleted, R renamed):\n")
	b.WriteString(files)
	if files != "" && !strings.HasSuffix(files, "\n") {
		b.WriteByte('\n')
	}
	b.WriteString("\nStaged diff:\n")
	b.WriteString(diff)
	return b.String(), files, nil
}

// gitStream runs a git command with its output streamed to the terminal.
func gitStream(args ...string) error {
	cmd := exec.Command("git", args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func commit(subject string) error {
	if err := gitStream("commit", "-m", subject); err != nil {
		return fmt.Errorf("git commit failed: %w", err)
	}
	return nil
}

// currentBranch returns the checked-out branch, or errDetached.
func currentBranch() (string, error) {
	out, err := gitOutput("symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		return "", errDetached
	}
	return strings.TrimSpace(out), nil
}

// push pushes the current branch, setting origin as upstream when none exists.
func push() error {
	branch, err := currentBranch()
	if err != nil {
		return fmt.Errorf("%w (commit kept)", err)
	}
	args := []string{"push"}
	if _, err := gitOutput("rev-parse", "--abbrev-ref", "@{u}"); err != nil {
		args = []string{"push", "-u", "origin", "HEAD"}
	} else if upstreamRenamed(branch) {
		// push.default=simple refuses an upstream with another name.
		args = []string{"-c", "push.default=upstream", "push"}
	}
	if err := gitStream(args...); err != nil {
		return fmt.Errorf("git %s failed (commit kept): %w", strings.Join(args, " "), err)
	}
	return nil
}

// upstreamRenamed reports whether branch tracks a differently named branch
// while push.default is unset or simple, which makes a plain push fail.
func upstreamRenamed(branch string) bool {
	merge, err := gitOutput("config", "--get", "branch."+branch+".merge")
	if err != nil || strings.TrimSpace(merge) == "refs/heads/"+branch {
		return false
	}
	mode, _ := gitOutput("config", "--get", "push.default")
	mode = strings.TrimSpace(mode)
	return mode == "" || mode == "simple"
}

// truncateUTF8 cuts s to at most max bytes without splitting a rune.
func truncateUTF8(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
