package app

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// fakeDiff builds git diff output with files sections, each carrying lines
// body lines after its hunk header.
func fakeDiff(files, body int) string {
	var b strings.Builder
	for i := range files {
		fmt.Fprintf(&b, "diff --git a/f%d.txt b/f%d.txt\n", i, i)
		fmt.Fprintf(&b, "index 0000000..1111111 100644\n--- a/f%d.txt\n+++ b/f%d.txt\n", i, i)
		fmt.Fprintf(&b, "@@ -1,%d +1,%d @@\n", body, body)
		for j := range body {
			fmt.Fprintf(&b, "+change %d in file %d with padding\n", j, i)
		}
	}
	return b.String()
}

func TestCapDiffKeepsEveryFileHeader(t *testing.T) {
	const files = 4
	out := fakeDiff(files, 200)
	if len(out) <= maxDiffBytes {
		t.Fatalf("fixture is %d bytes, want more than %d", len(out), maxDiffBytes)
	}

	got := capDiff(out)
	if n := strings.Count(got, "diff --git "); n != files {
		t.Errorf("kept %d file headers, want %d", n, files)
	}
	if n := strings.Count(got, fileTruncatedMarker); n != files {
		t.Errorf("marked %d truncated files, want %d", n, files)
	}
	if limit := maxDiffBytes + files*len(fileTruncatedMarker); len(got) > limit {
		t.Errorf("capDiff returned %d bytes, want at most %d", len(got), limit)
	}
	if !strings.HasSuffix(got, "\n") {
		t.Error("capDiff cut mid-line")
	}
	last := -1
	for i := range files {
		idx := strings.Index(got, fmt.Sprintf("+++ b/f%d.txt", i))
		if idx < 0 {
			t.Fatalf("file %d header missing", i)
		}
		if idx < last {
			t.Errorf("file %d out of order", i)
		}
		last = idx
		if !strings.Contains(got, fmt.Sprintf("+change 0 in file %d", i)) {
			t.Errorf("file %d lost its first body line", i)
		}
	}
}

func TestCapDiffEqualSharesLetShortFilesGiveBack(t *testing.T) {
	const body = 300
	small := "diff --git a/small.txt b/small.txt\n--- a/small.txt\n+++ b/small.txt\n@@ -1 +1 @@\n+tiny\n"
	var b strings.Builder
	b.WriteString(small)
	for _, name := range []string{"big1.txt", "big2.txt"} {
		fmt.Fprintf(&b, "diff --git a/%s b/%s\n--- a/%s\n+++ b/%s\n@@ -1,%d +1,%d @@\n", name, name, name, name, body, body)
		for j := range body {
			fmt.Fprintf(&b, "+%s line %d with padding padding padding\n", name, j)
		}
	}

	got := capDiff(b.String())
	if !strings.Contains(got, small) {
		t.Error("small file was cut or marked truncated")
	}
	if n := strings.Count(got, fileTruncatedMarker); n != 2 {
		t.Errorf("marked %d files truncated, want 2", n)
	}
}

func TestAllocateDiffGivesBackUnusedShare(t *testing.T) {
	bodies := []string{strings.Repeat("x", 10), strings.Repeat("x", 1000), strings.Repeat("x", 1000)}
	got := allocateDiff(len(bodies), bodies, 900)
	want := []int{10, 445, 445}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("allocateDiff = %v, want %v", got, want)
		}
	}
}

func TestCapDiffFallsBackWhenHeadersDoNotFit(t *testing.T) {
	out := fakeDiff(300, 1)
	got := capDiff(out)
	if len(got) > maxDiffBytes+len(diffTruncatedMarker) {
		t.Errorf("capDiff returned %d bytes, want at most %d", len(got), maxDiffBytes+len(diffTruncatedMarker))
	}
	if !strings.Contains(got, diffTruncatedMarker) {
		t.Error("fallback output is missing the truncation marker")
	}
}

func TestCapFiles(t *testing.T) {
	list := func(n int) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, "M\tfile%d.go\n", i)
		}
		return b.String()
	}
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", ""},
		{"under cap", list(3), list(3)},
		{"at cap", list(maxFileLines), list(maxFileLines)},
		{"over cap", list(maxFileLines + 7), list(maxFileLines) + "… and 7 more files\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := capFiles(tt.in); got != tt.want {
				t.Fatalf("capFiles() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestCutLines(t *testing.T) {
	tests := []struct {
		name  string
		in    string
		limit int
		want  string
	}{
		{"under limit", "abc\n", 10, "abc\n"},
		{"line boundary", "abc\ndef\n", 6, "abc\n"},
		{"zero limit", "abc\n", 0, ""},
		{"single long line", strings.Repeat("é", 10), 5, strings.Repeat("é", 2)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := cutLines(tt.in, tt.limit)
			if got != tt.want {
				t.Fatalf("cutLines(%q, %d) = %q, want %q", tt.in, tt.limit, got, tt.want)
			}
			if !utf8.ValidString(got) {
				t.Fatalf("cutLines(%q, %d) split a character", tt.in, tt.limit)
			}
			if len(got) > tt.limit {
				t.Fatalf("cutLines(%q, %d) returned %d bytes", tt.in, tt.limit, len(got))
			}
		})
	}
}

func TestCapDiffKeepsSmallDiff(t *testing.T) {
	out := fakeDiff(2, 3)
	if got := capDiff(out); got != out {
		t.Errorf("capDiff changed a diff under the cap:\n got: %q\nwant: %q", got, out)
	}
}

func TestStagedDiffFromSubdirectory(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	run("init", "-q")
	write("root.txt", "root\n")
	write("sub/s.txt", "sub\n")
	excluded := []string{
		"sub/deps.lock", "package-lock.json", "go.sum",
		"web/package-lock.json", "web/go.sum", "web/pnpm-lock.yaml", "web/bun.lockb",
	}
	for _, name := range excluded {
		write(name, "lock\n")
	}
	run("add", ".")
	t.Chdir(filepath.Join(dir, "sub"))

	diff, err := stagedDiff()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"root.txt", "sub/s.txt"} {
		if !strings.Contains(diff, want) {
			t.Errorf("diff is missing %s", want)
		}
	}
	for _, name := range excluded {
		if strings.Contains(diff, name) {
			t.Errorf("diff includes excluded %s", name)
		}
	}
}

func TestParseNameStatus(t *testing.T) {
	out := "M\x00main.go\x00A\x00new file.go\x00R100\x00old.go\x00new.go\x00"
	got, err := parseNameStatus(out)
	if err != nil {
		t.Fatal(err)
	}
	want := []stagedChange{
		{Status: "M", Path: "main.go"},
		{Status: "A", Path: "new file.go"},
		{Status: "R100", OldPath: "old.go", Path: "new.go"},
	}
	if len(got) != len(want) {
		t.Fatalf("parseNameStatus returned %d records, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("record %d = %+v, want %+v", i, got[i], want[i])
		}
	}

	if got, err := parseNameStatus(""); err != nil || len(got) != 0 {
		t.Errorf("empty output: %v, %v; want nil, nil", got, err)
	}
	if _, err := parseNameStatus("R100\x00old.go"); err == nil {
		t.Error("truncated rename parsed without an error")
	}
}

func TestParseNumstat(t *testing.T) {
	out := "12\t4\tmain.go\x00-\t-\tassets/logo.png\x001\t0\t\x00old.go\x00new.go\x00"
	got, err := parseNumstat(out)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]lineCount{
		"main.go":         {Added: 12, Deleted: 4},
		"assets/logo.png": {Binary: true},
		"new.go":          {Added: 1, Deleted: 0},
	}
	if len(got) != len(want) {
		t.Fatalf("parseNumstat returned %d records, want %d", len(got), len(want))
	}
	for path, count := range want {
		if got[path] != count {
			t.Errorf("%s = %+v, want %+v", path, got[path], count)
		}
	}

	if _, err := parseNumstat("12\t4\x00"); err == nil {
		t.Error("malformed record parsed without an error")
	}
}

func TestFormatFileList(t *testing.T) {
	changes := []stagedChange{
		{Status: "M", Path: "a.go"},
		{Status: "R100", OldPath: "b.go", Path: "c.go"},
	}
	want := "M\ta.go\nR100\tb.go\tc.go\n"
	if got := formatFileList(changes); got != want {
		t.Errorf("formatFileList = %q, want %q", got, want)
	}
}

func TestStagedChanges(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-q")
	run("config", "user.name", "t")
	run("config", "user.email", "t@example.com")
	t.Chdir(dir)

	if got, err := stagedChanges(); err != nil || len(got) != 0 {
		t.Fatalf("empty index: %v, %v; want nil, nil", got, err)
	}

	write("a.txt", "one\n")
	write("gone.txt", "gone\n")
	write("old.go", "package old\n")
	run("add", ".")
	run("commit", "-q", "-m", "Init")

	write("a.txt", "one\ntwo\n")
	write("new file.txt", "new\n")
	if err := os.Remove(filepath.Join(dir, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "logo.png"), []byte{0, 1, 2, 3}, 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", "-A")
	run("mv", "old.go", "renamed.go")

	changes, err := stagedChanges()
	if err != nil {
		t.Fatal(err)
	}
	byPath := make(map[string]stagedChange, len(changes))
	for _, change := range changes {
		byPath[change.Path] = change
	}

	tests := []struct {
		path           string
		status         string
		oldPath        string
		added, deleted int
		binary         bool
	}{
		{"a.txt", "M", "", 1, 0, false},
		{"new file.txt", "A", "", 1, 0, false},
		{"gone.txt", "D", "", 0, 1, false},
		{"renamed.go", "R", "old.go", 0, 0, false},
		{"logo.png", "A", "", 0, 0, true},
	}
	for _, tt := range tests {
		change, ok := byPath[tt.path]
		if !ok {
			t.Errorf("%s missing from %+v", tt.path, changes)
			continue
		}
		if !strings.HasPrefix(change.Status, tt.status) {
			t.Errorf("%s status = %q, want prefix %q", tt.path, change.Status, tt.status)
		}
		if change.OldPath != tt.oldPath {
			t.Errorf("%s old path = %q, want %q", tt.path, change.OldPath, tt.oldPath)
		}
		if change.Added != tt.added || change.Deleted != tt.deleted {
			t.Errorf("%s lines = +%d −%d, want +%d −%d", tt.path, change.Added, change.Deleted, tt.added, tt.deleted)
		}
		if change.Binary != tt.binary {
			t.Errorf("%s binary = %v, want %v", tt.path, change.Binary, tt.binary)
		}
	}
}

func TestShortHash(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run("init", "-q")
	run("config", "user.name", "t")
	run("config", "user.email", "t@example.com")
	run("commit", "-q", "--allow-empty", "-m", "Init")
	t.Chdir(dir)

	got, err := shortHash()
	if err != nil {
		t.Fatal(err)
	}
	if want := run("rev-parse", "--short", "HEAD"); got != want {
		t.Errorf("shortHash() = %q, want %q", got, want)
	}
}

func TestGitStreamKeepsStdoutClean(t *testing.T) {
	stdout, err := os.CreateTemp(t.TempDir(), "stdout")
	if err != nil {
		t.Fatal(err)
	}
	stderr, err := os.CreateTemp(t.TempDir(), "stderr")
	if err != nil {
		t.Fatal(err)
	}
	origOut, origErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = stdout, stderr
	err = gitStream("--version")
	os.Stdout, os.Stderr = origOut, origErr
	if err != nil {
		t.Fatal(err)
	}

	if out, _ := os.ReadFile(stdout.Name()); len(out) != 0 {
		t.Errorf("stdout = %q, want empty", out)
	}
	if out, _ := os.ReadFile(stderr.Name()); !bytes.HasPrefix(out, []byte("git version")) {
		t.Errorf("stderr = %q, want git's output", out)
	}
}

func TestPush(t *testing.T) {
	setup := func(t *testing.T) (run func(args ...string) string) {
		// A global push.default or signing setting would change what push does.
		t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
		dir := t.TempDir()
		run = func(args ...string) string {
			t.Helper()
			cmd := exec.Command("git", args...)
			cmd.Dir = filepath.Join(dir, "work")
			if args[0] == "init" {
				cmd.Dir = dir
			}
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
			return strings.TrimSpace(string(out))
		}
		run("init", "-q", "--bare", "remote.git")
		run("init", "-q", "-b", "main", "work")
		run("config", "user.name", "t")
		run("config", "user.email", "t@example.com")
		run("remote", "add", "origin", filepath.Join(dir, "remote.git"))
		run("commit", "-q", "--allow-empty", "-m", "Init")
		t.Chdir(filepath.Join(dir, "work"))
		return run
	}

	t.Run("no upstream", func(t *testing.T) {
		run := setup(t)
		if err := push(); err != nil {
			t.Fatal(err)
		}
		if got := run("rev-parse", "--abbrev-ref", "@{u}"); got != "origin/main" {
			t.Errorf("upstream = %q", got)
		}
		if got, _ := pushTarget(); got != "origin/main" {
			t.Errorf("pushTarget() = %q", got)
		}
	})

	t.Run("renamed upstream", func(t *testing.T) {
		run := setup(t)
		run("push", "-q", "-u", "origin", "main")
		run("checkout", "-q", "-b", "trunk", "--track", "origin/main")
		run("commit", "-q", "--allow-empty", "-m", "Next")
		before := run("ls-remote", "origin")
		if err := checkPush(); err == nil || !strings.Contains(err.Error(), "trunk tracks origin/main") {
			t.Errorf("checkPush() = %v, want a renamed upstream error", err)
		}
		err := push()
		if err == nil {
			t.Fatal("push() succeeded, want git to refuse")
		}
		if !strings.HasPrefix(err.Error(), "git push failed (commit kept)") {
			t.Errorf("push() error = %q", err)
		}
		if after := run("ls-remote", "origin"); after != before {
			t.Errorf("remote changed from %q to %q", before, after)
		}

		run("config", "push.default", "upstream")
		if err := checkPush(); err != nil {
			t.Fatalf("checkPush() with push.default=upstream: %v", err)
		}
		if err := push(); err != nil {
			t.Fatal(err)
		}
		if run("rev-parse", "origin/main") != run("rev-parse", "HEAD") {
			t.Error("origin/main was not updated")
		}
	})

	t.Run("renamed upstream with separate push remote", func(t *testing.T) {
		run := setup(t)
		run("push", "-q", "-u", "origin", "main")
		run("remote", "add", "fork", run("remote", "get-url", "origin"))
		run("config", "remote.pushDefault", "fork")
		run("checkout", "-q", "-b", "feature", "--track", "origin/main")
		if err := checkPush(); err != nil {
			t.Fatal(err)
		}
		if err := push(); err != nil {
			t.Fatal(err)
		}
		if run("ls-remote", "origin", "refs/heads/feature") == "" {
			t.Error("feature was not pushed")
		}
		// Git cannot name a single destination here under push.default=simple.
		if got, ok := pushTarget(); ok {
			t.Errorf("pushTarget() = %q, want none", got)
		}
		run("config", "push.default", "current")
		if got, _ := pushTarget(); got != "fork/feature" {
			t.Errorf("pushTarget() = %q, want fork/feature", got)
		}
	})

	t.Run("no origin", func(t *testing.T) {
		run := setup(t)
		if err := checkPush(); err != nil {
			t.Fatalf("checkPush() with origin: %v", err)
		}
		run("remote", "rename", "origin", "other")
		if err := checkPush(); !errors.Is(err, errNoOrigin) {
			t.Fatalf("checkPush() = %v, want errNoOrigin", err)
		}
		run("push", "-q", "-u", "other", "main")
		if err := checkPush(); err != nil {
			t.Fatalf("checkPush() tracking another remote: %v", err)
		}
	})

	t.Run("detached", func(t *testing.T) {
		run := setup(t)
		run("checkout", "-q", "--detach")
		if err := checkPush(); !errors.Is(err, errDetached) {
			t.Errorf("checkPush() = %v, want errDetached", err)
		}
		if err := push(); !errors.Is(err, errDetached) {
			t.Fatalf("err = %v, want errDetached", err)
		}
	})
}

func TestPreviewAllLeavesRealIndex(t *testing.T) {
	setup := func(t *testing.T) (dir string, run func(args ...string)) {
		t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
		// t.Setenv restores GIT_INDEX_FILE after the test; previewAll sets it.
		t.Setenv("GIT_INDEX_FILE", "")
		if err := os.Unsetenv("GIT_INDEX_FILE"); err != nil {
			t.Fatal(err)
		}
		dir = t.TempDir()
		run = func(args ...string) {
			t.Helper()
			cmd := exec.Command("git", args...)
			cmd.Dir = dir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		run("init", "-q")
		run("config", "user.name", "t")
		run("config", "user.email", "t@example.com")
		t.Chdir(dir)
		return dir, run
	}
	write := func(t *testing.T, dir, name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	preview := func(t *testing.T) string {
		t.Helper()
		cleanup, err := previewAll()
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		changes, err := stagedChanges()
		if err != nil {
			t.Fatal(err)
		}
		return formatFileList(changes)
	}

	t.Run("existing index", func(t *testing.T) {
		dir, run := setup(t)
		write(t, dir, "a.txt", "a\n")
		write(t, dir, "b.txt", "b\n")
		run("add", ".")
		run("commit", "-q", "-m", "Init")
		write(t, dir, "a.txt", "a2\n")
		run("add", "a.txt")
		write(t, dir, "b.txt", "b2\n")
		write(t, dir, "c.txt", "c\n")
		indexPath := filepath.Join(dir, ".git", "index")
		before, err := os.ReadFile(indexPath)
		if err != nil {
			t.Fatal(err)
		}

		files := preview(t)
		for _, want := range []string{"M\ta.txt", "M\tb.txt", "A\tc.txt"} {
			if !strings.Contains(files, want) {
				t.Errorf("preview is missing %q in %q", want, files)
			}
		}
		after, err := os.ReadFile(indexPath)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(before, after) {
			t.Error("real index changed")
		}
	})

	t.Run("no index yet", func(t *testing.T) {
		dir, _ := setup(t)
		write(t, dir, "a.txt", "a\n")

		if files := preview(t); !strings.Contains(files, "A\ta.txt") {
			t.Errorf("preview = %q, want a.txt added", files)
		}
		if _, err := os.Stat(filepath.Join(dir, ".git", "index")); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("real index was created: %v", err)
		}
	})
}
