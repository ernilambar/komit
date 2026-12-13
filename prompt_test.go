package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	"charm.land/huh/v2"
)

func TestIsTTYRejectsNonTerminals(t *testing.T) {
	devNull, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = devNull.Close() }()

	file, err := os.CreateTemp(t.TempDir(), "not-a-tty")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()

	pipe, pipeW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pipe.Close() }()
	defer func() { _ = pipeW.Close() }()

	tests := []struct {
		name string
		f    *os.File
	}{
		{"dev null", devNull},
		{"regular file", file},
		{"pipe", pipe},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if isTTY(tt.f) {
				t.Errorf("isTTY(%s) = true, want false", tt.name)
			}
		})
	}
}

func TestRenderChanges(t *testing.T) {
	changes := []stagedChange{
		{Status: "M", Path: "main.go", Added: 6, Deleted: 2},
		{Status: "A", Path: "prompt.go", Added: 132},
		{Status: "D", Path: "legacy.go", Deleted: 19},
	}
	var buf bytes.Buffer
	renderChanges(&buf, changes, false)
	want := "3 files · +138 −21\n\n" +
		"  M  main.go\n" +
		"  A  prompt.go\n" +
		"  D  legacy.go\n"
	if got := buf.String(); got != want {
		t.Errorf("renderChanges mismatch:\ngot:\n%q\nwant:\n%q", got, want)
	}
}

func TestRenderChangesRenameAndBinary(t *testing.T) {
	changes := []stagedChange{
		{Status: "R100", OldPath: "old/settings.go", Path: "internal/settings.go", Added: 8, Deleted: 8},
		{Status: "M", Path: "logo.png", Binary: true},
	}
	var buf bytes.Buffer
	renderChanges(&buf, changes, false)
	want := "2 files · +8 −8\n\n" +
		"  R  old/settings.go → internal/settings.go\n" +
		"  M  logo.png\n"
	if got := buf.String(); got != want {
		t.Errorf("renderChanges mismatch:\ngot:\n%q\nwant:\n%q", got, want)
	}
}

func TestRenderChangesCapsRows(t *testing.T) {
	changes := make([]stagedChange, 12)
	for i := range changes {
		changes[i] = stagedChange{Status: "M", Path: fmt.Sprintf("file%d.go", i), Added: 1}
	}
	var buf bytes.Buffer
	renderChanges(&buf, changes, false)
	out := buf.String()
	if !strings.Contains(out, "12 files · +12 −0") {
		t.Errorf("header does not count every file:\n%s", out)
	}
	if !strings.Contains(out, "… and 2 more files") {
		t.Errorf("missing truncated-row notice:\n%s", out)
	}
	if strings.Contains(out, "file10.go") {
		t.Errorf("rendered a row past the cap:\n%s", out)
	}
}

func TestRenderChangesColor(t *testing.T) {
	changes := []stagedChange{{Status: "A", Path: "a.go", Added: 1}}
	var plain, colored bytes.Buffer
	renderChanges(&plain, changes, false)
	renderChanges(&colored, changes, true)

	if strings.Contains(plain.String(), "\x1b[") {
		t.Errorf("plain output contains ANSI escapes:\n%q", plain.String())
	}
	for _, want := range []string{ansiGreen, ansiRed, ansiReset} {
		if !strings.Contains(colored.String(), want) {
			t.Errorf("colored output is missing %q:\n%q", want, colored.String())
		}
	}
}

func TestShortenPath(t *testing.T) {
	const path = "internal/very/deeply/nested/name.go"
	got := shortenPath(path, 20)
	if n := len([]rune(got)); n > 20 {
		t.Errorf("shortenPath returned %d runes, want at most 20: %q", n, got)
	}
	if !strings.Contains(got, "…") || !strings.HasSuffix(got, "name.go") {
		t.Errorf("shortenPath = %q, want a middle truncation keeping the base name", got)
	}
	if got := shortenPath("short.go", 20); got != "short.go" {
		t.Errorf("shortenPath changed a short path: %q", got)
	}
}

func TestFallbackToWriteOwn(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"no error", nil, false},
		{"no subjects", errNoSubjects, true},
		{"token limit", errTokenLimit, true},
		{"timeout", fmt.Errorf("request timed out: %w", context.DeadlineExceeded), true},
		{"http status", &httpStatusError{Code: 500, Body: "boom"}, true},
		{"cancelled", huh.ErrUserAborted, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := fallbackToWriteOwn(tt.err); got != tt.want {
				t.Errorf("fallbackToWriteOwn(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}
