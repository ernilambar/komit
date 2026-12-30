package app

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"strconv"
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
	":(top,exclude,glob)**/package-lock.json",
	":(top,exclude,glob)**/pnpm-lock.yaml",
	":(top,exclude,glob)**/bun.lockb",
	":(top,exclude,glob)**/go.sum",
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
	errNoOrigin      = errors.New("no upstream branch and no origin remote — add one or pass --no-push")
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

// stagedChange is one staged path with its status and line counts. OldPath is
// set for renames and copies, where Path is the destination.
type stagedChange struct {
	Status  string
	OldPath string
	Path    string
	Added   int
	Deleted int
	Binary  bool
}

// lineCount is one numstat record.
type lineCount struct {
	Added   int
	Deleted int
	Binary  bool
}

// stagedChanges lists every staged path with its status and line counts.
// Statuses and counts come from separate NUL-delimited commands: name-status
// encodes renames as one record with two paths, numstat as an empty path
// followed by two path fields.
func stagedChanges() ([]stagedChange, error) {
	names, err := gitOutput("diff", "--cached", "--name-status", "-z")
	if err != nil {
		return nil, fmt.Errorf("git diff --cached --name-status: %w", err)
	}
	changes, err := parseNameStatus(names)
	if err != nil {
		return nil, err
	}

	countsOut, err := gitOutput("diff", "--cached", "--numstat", "-z")
	if err != nil {
		return nil, fmt.Errorf("git diff --cached --numstat: %w", err)
	}
	counts, err := parseNumstat(countsOut)
	if err != nil {
		return nil, err
	}
	for i := range changes {
		count, ok := counts[changes[i].Path]
		if !ok {
			continue
		}
		changes[i].Added = count.Added
		changes[i].Deleted = count.Deleted
		changes[i].Binary = count.Binary
	}
	return changes, nil
}

// parseNameStatus parses NUL-delimited name-status output. Rename and copy
// records carry the old path followed by the new path.
func parseNameStatus(out string) ([]stagedChange, error) {
	fields := strings.Split(out, "\x00")
	var changes []stagedChange
	for i := 0; i < len(fields); {
		status := fields[i]
		i++
		if status == "" {
			continue
		}
		if i >= len(fields) {
			return nil, errors.New("git diff --cached --name-status: truncated record")
		}
		path := fields[i]
		i++
		change := stagedChange{Status: status, Path: path}
		if status[0] == 'R' || status[0] == 'C' {
			if i >= len(fields) {
				return nil, errors.New("git diff --cached --name-status: truncated rename")
			}
			change.OldPath = path
			change.Path = fields[i]
			i++
		}
		changes = append(changes, change)
	}
	return changes, nil
}

// parseNumstat parses NUL-delimited numstat output keyed by destination path.
// A rename or copy leaves the inline path empty and appends old then new path.
func parseNumstat(out string) (map[string]lineCount, error) {
	fields := strings.Split(out, "\x00")
	counts := make(map[string]lineCount)
	for i := 0; i < len(fields); {
		record := fields[i]
		i++
		if record == "" {
			continue
		}
		parts := strings.SplitN(record, "\t", 3)
		if len(parts) != 3 {
			return nil, errors.New("git diff --cached --numstat: malformed record")
		}
		path := parts[2]
		if path == "" {
			if i+1 >= len(fields) {
				return nil, errors.New("git diff --cached --numstat: truncated rename")
			}
			path = fields[i+1]
			i += 2
		}
		count := lineCount{}
		if parts[0] == "-" && parts[1] == "-" {
			count.Binary = true
		} else {
			added, err := strconv.Atoi(parts[0])
			if err != nil {
				return nil, fmt.Errorf("git diff --cached --numstat: %w", err)
			}
			deleted, err := strconv.Atoi(parts[1])
			if err != nil {
				return nil, fmt.Errorf("git diff --cached --numstat: %w", err)
			}
			count.Added = added
			count.Deleted = deleted
		}
		counts[path] = count
	}
	return counts, nil
}

// formatFileList renders changes in name-status form for the model.
func formatFileList(changes []stagedChange) string {
	var b strings.Builder
	for _, change := range changes {
		b.WriteString(change.Status)
		b.WriteByte('\t')
		if change.OldPath != "" {
			b.WriteString(change.OldPath)
			b.WriteByte('\t')
		}
		b.WriteString(change.Path)
		b.WriteByte('\n')
	}
	return b.String()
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
// diff sent to the model. It also returns every staged change for display.
func buildModelInput() (string, []stagedChange, error) {
	changes, err := stagedChanges()
	if err != nil {
		return "", nil, err
	}
	diff, err := stagedDiff()
	if err != nil {
		return "", nil, err
	}
	files := capFiles(formatFileList(changes))

	var b strings.Builder
	b.WriteString("Staged files (A added, M modified, D deleted, R renamed):\n")
	b.WriteString(files)
	if files != "" && !strings.HasSuffix(files, "\n") {
		b.WriteByte('\n')
	}
	b.WriteString("\nStaged diff:\n")
	b.WriteString(diff)
	return b.String(), changes, nil
}

// gitStream runs a git command with its output streamed live to stderr, so
// stdout carries only the subject.
func gitStream(args ...string) error {
	cmd := exec.Command("git", args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	return cmd.Run()
}

func commit(subject string) error {
	if err := gitStream("commit", "-q", "-m", subject); err != nil {
		return fmt.Errorf("git commit failed: %w", err)
	}
	return nil
}

// shortHash returns the abbreviated hash of HEAD.
func shortHash() (string, error) {
	out, err := gitOutput("rev-parse", "--short", "HEAD")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// currentBranch returns the checked-out branch, or errDetached.
func currentBranch() (string, error) {
	out, err := gitOutput("symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil {
		return "", errDetached
	}
	return strings.TrimSpace(out), nil
}

// upstream returns the current branch's upstream, e.g. "origin/main", and
// whether one exists.
func upstream() (string, bool) {
	out, err := gitOutput("rev-parse", "--abbrev-ref", "@{u}")
	return strings.TrimSpace(out), err == nil
}

// pushTarget returns where a plain push of the current branch goes, e.g.
// "origin/main", and whether git can name one. It differs from upstream when a
// separate push remote is set.
func pushTarget() (string, bool) {
	out, err := gitOutput("rev-parse", "--abbrev-ref", "@{push}")
	return strings.TrimSpace(out), err == nil
}

// checkPush reports problems that would make push fail, so they surface before
// the commit is made.
func checkPush() error {
	branch, err := currentBranch()
	if err != nil {
		return err
	}
	up, ok := upstream()
	if !ok {
		if _, err := gitOutput("remote", "get-url", "origin"); err != nil {
			return errNoOrigin
		}
		return nil
	}
	if upstreamRenamed(branch) {
		return fmt.Errorf("branch %s tracks %s, which has a different name — run git push -u origin HEAD or pass --no-push", branch, up)
	}
	return nil
}

// push pushes the current branch, setting origin as upstream when none exists.
func push() error {
	if _, err := currentBranch(); err != nil {
		return fmt.Errorf("%w (commit kept)", err)
	}
	args := []string{"push"}
	if _, ok := upstream(); !ok {
		args = []string{"push", "-u", "origin", "HEAD"}
	}
	// -q stays out of args so the error names the command the user would run.
	quiet := append([]string{"push", "-q"}, args[1:]...)
	if err := gitStream(quiet...); err != nil {
		return fmt.Errorf("git %s failed (commit kept): %w", strings.Join(args, " "), err)
	}
	return nil
}

// upstreamRenamed reports whether branch tracks a differently named branch
// while push.default is unset or simple, which makes a plain push fail. With a
// separate push remote, simple pushes to the same name instead, so that is fine.
func upstreamRenamed(branch string) bool {
	get := func(key string) string {
		out, _ := gitOutput("config", "--get", key)
		return strings.TrimSpace(out)
	}
	merge := get("branch." + branch + ".merge")
	if merge == "" || merge == "refs/heads/"+branch {
		return false
	}
	if mode := get("push.default"); mode != "" && mode != "simple" {
		return false
	}
	pushRemote := get("branch." + branch + ".pushRemote")
	if pushRemote == "" {
		pushRemote = get("remote.pushDefault")
	}
	return pushRemote == "" || pushRemote == get("branch."+branch+".remote")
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
