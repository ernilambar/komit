package main

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// isolateConfig clears KOMIT_* env vars and points the default config path at
// an empty temp dir, returning the path komit will read.
func isolateConfig(t *testing.T) string {
	t.Helper()
	for _, name := range []string{"KOMIT_CONFIG", "KOMIT_BASE_URL", "KOMIT_MODEL", "KOMIT_API_KEY", "KOMIT_REASONING_EFFORT"} {
		t.Setenv(name, "")
	}
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	return filepath.Join(dir, "komit", configFileName)
}

// configBody builds file content from key/value pairs. Only this helper and the
// parse-error cases know the file format.
func configBody(kv map[string]string) string {
	var b strings.Builder
	for _, key := range slices.Sorted(maps.Keys(kv)) {
		fmt.Fprintf(&b, "%s = %q\n", key, kv[key])
	}
	return b.String()
}

// editorScript writes an executable shell script that receives the config path
// as $1, and returns its path.
func editorScript(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "editor.sh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeConfig(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLoadConfig(t *testing.T) {
	tests := []struct {
		name    string
		file    *string
		env     map[string]string
		want    config
		sources map[string]string
		wantErr string
	}{
		{
			name: "no file, no env",
			want: config{},
		},
		{
			name:    "file only",
			file:    ptr(configBody(map[string]string{"base_url": "http://h/v1/", "model": "m", "api_key": "k", "reasoning_effort": "none"})),
			want:    config{BaseURL: "http://h/v1", Model: "m", APIKey: "k", ReasoningEffort: "none"},
			sources: map[string]string{"KOMIT_BASE_URL": "file", "KOMIT_MODEL": "file", "KOMIT_API_KEY": "file", "KOMIT_REASONING_EFFORT": "file"},
		},
		{
			name:    "env beats file",
			file:    ptr(configBody(map[string]string{"base_url": "http://file", "model": "file-model"})),
			env:     map[string]string{"KOMIT_MODEL": "env-model"},
			want:    config{BaseURL: "http://file", Model: "env-model"},
			sources: map[string]string{"KOMIT_BASE_URL": "file", "KOMIT_MODEL": "env"},
		},
		{
			name: "empty file",
			file: ptr(""),
			want: config{},
		},
		{
			name: "template is an empty config",
			file: ptr(configTemplate),
			want: config{},
		},
		{
			name:    "invalid syntax",
			file:    ptr("base_url = "),
			wantErr: "unexpected EOF",
		},
		{
			name:    "unknown key",
			file:    ptr("baseUrl = \"x\"\n"),
			wantErr: `unknown key "baseUrl"`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := isolateConfig(t)
			if tt.file != nil {
				writeConfig(t, path, *tt.file)
			}
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			got, err := loadConfig()
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.Path != path {
				t.Errorf("Path = %q, want %q", got.Path, path)
			}
			if got.FileFound != (tt.file != nil) {
				t.Errorf("FileFound = %v, want %v", got.FileFound, tt.file != nil)
			}
			if got.BaseURL != tt.want.BaseURL || got.Model != tt.want.Model || got.APIKey != tt.want.APIKey || got.ReasoningEffort != tt.want.ReasoningEffort {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
			if len(got.Sources) != len(tt.sources) {
				t.Errorf("Sources = %v, want %v", got.Sources, tt.sources)
			}
			for k, v := range tt.sources {
				if got.Sources[k] != v {
					t.Errorf("Sources[%s] = %q, want %q", k, got.Sources[k], v)
				}
			}
		})
	}
}

func TestConfigPath(t *testing.T) {
	isolateConfig(t)
	home := t.TempDir()
	t.Setenv("HOME", home)

	t.Setenv("XDG_CONFIG_HOME", "")
	if got, explicit := configPath(); got != filepath.Join(home, ".config", "komit", configFileName) || explicit {
		t.Errorf("HOME fallback = %q, %v", got, explicit)
	}

	t.Setenv("XDG_CONFIG_HOME", "/xdg")
	if got, explicit := configPath(); got != filepath.Join("/xdg", "komit", configFileName) || explicit {
		t.Errorf("XDG = %q, %v", got, explicit)
	}

	t.Setenv("KOMIT_CONFIG", "/custom.json")
	if got, explicit := configPath(); got != "/custom.json" || !explicit {
		t.Errorf("KOMIT_CONFIG = %q, %v", got, explicit)
	}
}

func TestLoadConfigMissingExplicitFile(t *testing.T) {
	isolateConfig(t)
	t.Setenv("KOMIT_CONFIG", filepath.Join(t.TempDir(), "missing.json"))
	if _, err := loadConfig(); err == nil {
		t.Fatal("want error for missing KOMIT_CONFIG file")
	}
}

func TestValidateMentionsConfigFile(t *testing.T) {
	path := filepath.Join("/p", configFileName)
	err := config{Path: path}.validate()
	want := "KOMIT_BASE_URL and KOMIT_MODEL not set (or base_url and model in " + path + ")"
	if err == nil || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}
}

func ptr(s string) *string { return &s }

func TestLoadConfigFileExposed(t *testing.T) {
	tests := []struct {
		name    string
		content string
		perm    os.FileMode
		want    bool
	}{
		{"key, world-readable", configBody(map[string]string{"api_key": "k"}), 0o644, true},
		{"key, group-readable", configBody(map[string]string{"api_key": "k"}), 0o640, true},
		{"key, owner-only", configBody(map[string]string{"api_key": "k"}), 0o600, false},
		{"no key, world-readable", configBody(map[string]string{"model": "m"}), 0o644, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := isolateConfig(t)
			writeConfig(t, path, tt.content)
			if err := os.Chmod(path, tt.perm); err != nil {
				t.Fatal(err)
			}
			cfg, err := loadConfig()
			if err != nil {
				t.Fatal(err)
			}
			if cfg.FileExposed != tt.want {
				t.Errorf("FileExposed = %v, want %v", cfg.FileExposed, tt.want)
			}
			if got := cfg.exposedWarning() != ""; got != tt.want {
				t.Errorf("exposedWarning set = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestRunConfigEdit(t *testing.T) {
	const validBody = "printf 'base_url = \"http://x\"\\nmodel = \"m\"\\n' > \"$1\"\n"
	tests := []struct {
		name     string
		body     string
		wantExit int
		wantFile string
	}{
		{"creates the template when missing", "true", 0, configTemplate},
		{"keeps valid edits", validBody, 0, "base_url = \"http://x\"\nmodel = \"m\"\n"},
		{"rejects invalid syntax", "printf 'base_url = \\n' > \"$1\"", 1, ""},
		{"rejects unknown keys", "printf 'baseUrl = \"x\"\\n' > \"$1\"", 1, ""},
		{"fails when the editor fails", "exit 1", 1, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := isolateConfig(t)
			t.Setenv("VISUAL", "")
			t.Setenv("EDITOR", editorScript(t, tt.body))
			if got := runConfig([]string{"edit"}); got != tt.wantExit {
				t.Fatalf("exit = %d, want %d", got, tt.wantExit)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if perm := info.Mode().Perm(); perm != 0o600 {
				t.Errorf("mode = %v, want 0600", perm)
			}
			if tt.wantFile == "" {
				return
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != tt.wantFile {
				t.Errorf("file = %q, want %q", data, tt.wantFile)
			}
		})
	}
}

func TestRunConfigEditCreatesExplicitPath(t *testing.T) {
	isolateConfig(t)
	path := filepath.Join(t.TempDir(), "nested", "custom.toml")
	t.Setenv("KOMIT_CONFIG", path)
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", editorScript(t, "true"))
	if got := runConfig([]string{"edit"}); got != 0 {
		t.Fatalf("exit = %d, want 0", got)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

func TestRunConfigUsage(t *testing.T) {
	isolateConfig(t)
	for _, args := range [][]string{nil, {"path"}, {"edit", "extra"}} {
		if got := runConfig(args); got != 1 {
			t.Errorf("runConfig(%q) = %d, want 1", args, got)
		}
	}
}

func TestEditorWords(t *testing.T) {
	tests := []struct {
		name   string
		visual string
		editor string
		want   []string
	}{
		{"VISUAL wins", "vim", "nano", []string{"vim"}},
		{"EDITOR fallback", "", "nano", []string{"nano"}},
		{"Editor args kept", "", "code -w", []string{"code", "-w"}},
		{"TextEdit fallback", "", "", []string{"open", "-W", "-t"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("VISUAL", tt.visual)
			t.Setenv("EDITOR", tt.editor)
			if got := editorWords(); !slices.Equal(got, tt.want) {
				t.Errorf("editorWords() = %q, want %q", got, tt.want)
			}
		})
	}
}
