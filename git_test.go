package main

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
	write("sub/deps.lock", "lock\n")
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
	if strings.Contains(diff, "deps.lock") {
		t.Error("diff includes excluded deps.lock")
	}
}

func TestStagedShortstat(t *testing.T) {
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
	run("init", "-q")
	t.Chdir(dir)

	if got, err := stagedShortstat(); err != nil || got != "" {
		t.Fatalf("empty index: %q, %v; want empty, nil", got, err)
	}

	for name, content := range map[string]string{"a.txt": "a\n", "b.txt": "b\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("add", ".")

	got, err := stagedShortstat()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"2 files changed", "2 insertions(+)"} {
		if !strings.Contains(got, want) {
			t.Errorf("stagedShortstat = %q, missing %q", got, want)
		}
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
	})

	t.Run("renamed upstream", func(t *testing.T) {
		run := setup(t)
		run("push", "-q", "-u", "origin", "main")
		run("checkout", "-q", "-b", "trunk", "--track", "origin/main")
		run("commit", "-q", "--allow-empty", "-m", "Next")
		if err := push(); err != nil {
			t.Fatal(err)
		}
		if run("rev-parse", "origin/main") != run("rev-parse", "HEAD") {
			t.Error("origin/main was not updated")
		}
	})

	t.Run("detached", func(t *testing.T) {
		run := setup(t)
		run("checkout", "-q", "--detach")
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
		files, err := stagedFiles()
		if err != nil {
			t.Fatal(err)
		}
		return files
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
