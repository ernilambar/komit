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
			name:    "api_key_env names env var",
			file:    ptr(configBody(map[string]string{"api_key_env": "CUSTOM_KEY"})),
			env:     map[string]string{"CUSTOM_KEY": "secret"},
			want:    config{APIKey: "secret"},
			sources: map[string]string{"KOMIT_API_KEY": "env CUSTOM_KEY"},
		},
		{
			name:    "KOMIT_API_KEY beats api_key_env",
			file:    ptr(configBody(map[string]string{"api_key_env": "CUSTOM_KEY"})),
			env:     map[string]string{"CUSTOM_KEY": "file-env-key", "KOMIT_API_KEY": "override"},
			want:    config{APIKey: "override"},
			sources: map[string]string{"KOMIT_API_KEY": "env"},
		},
		{
			name: "api_key_env empty leaves key empty",
			file: ptr(configBody(map[string]string{"api_key_env": "CUSTOM_KEY"})),
			env:  map[string]string{"CUSTOM_KEY": ""},
			want: config{UnsetKeyEnv: "CUSTOM_KEY"},
		},
		{
			name:    "KOMIT_API_KEY covers empty api_key_env",
			file:    ptr(configBody(map[string]string{"api_key_env": "CUSTOM_KEY"})),
			env:     map[string]string{"CUSTOM_KEY": "", "KOMIT_API_KEY": "override"},
			want:    config{APIKey: "override"},
			sources: map[string]string{"KOMIT_API_KEY": "env"},
		},
		{
			name:    "api_key_env with dollar sign",
			file:    ptr(configBody(map[string]string{"api_key_env": "$CUSTOM_KEY"})),
			wantErr: `api_key_env must be an environment variable name such as OPENAI_API_KEY, got "$CUSTOM_KEY"`,
		},
		{
			name:    "api_key_env starting with digit",
			file:    ptr(configBody(map[string]string{"api_key_env": "1KEY"})),
			wantErr: `got "1KEY"`,
		},
		{
			name:    "api_key and api_key_env both set",
			file:    ptr(configBody(map[string]string{"api_key": "k", "api_key_env": "CUSTOM_KEY"})),
			wantErr: "set only one of api_key and api_key_env",
		},
		{
			name: "empty file",
			file: ptr(""),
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
		{
			name:    "unknown keys",
			file:    ptr("a = \"1\"\nb = \"2\"\n"),
			wantErr: `unknown keys "a", "b"`,
		},
		{
			name:    "wrong value type",
			file:    ptr("model = 5\n"),
			wantErr: `incompatible types`,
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
			if got.BaseURL != tt.want.BaseURL || got.Model != tt.want.Model || got.APIKey != tt.want.APIKey || got.ReasoningEffort != tt.want.ReasoningEffort || got.UnsetKeyEnv != tt.want.UnsetKeyEnv {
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

func TestLoadConfigCountAndPush(t *testing.T) {
	tests := []struct {
		name      string
		content   string
		wantCount int
		wantPush  bool
		wantSrc   string // sources of count and push, e.g. "file,"
		wantErr   string
	}{
		{"defaults", "", 1, true, ",", ""},
		{"file values", "count = 2\npush = false\n", 2, false, "file,file", ""},
		{"absent push keeps default", "count = 2\n", 2, true, "file,", ""},
		{"push true", "push = true\n", 1, true, ",file", ""},
		{"count zero", "count = 0\n", 0, false, "", "count must be 1 or 2, got 0"},
		{"count negative", "count = -1\n", 0, false, "", "count must be 1 or 2, got -1"},
		{"count too high", "count = 3\n", 0, false, "", "count must be 1 or 2, got 3"},
		{"count wrong type", "count = \"2\"\n", 0, false, "", "incompatible types"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := isolateConfig(t)
			writeConfig(t, path, tt.content)
			cfg, err := loadConfig()
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want containing %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Count != tt.wantCount || cfg.Push != tt.wantPush {
				t.Errorf("Count, Push = %d, %v; want %d, %v", cfg.Count, cfg.Push, tt.wantCount, tt.wantPush)
			}
			if src := cfg.Sources["count"] + "," + cfg.Sources["push"]; src != tt.wantSrc {
				t.Errorf("sources = %q, want %q", src, tt.wantSrc)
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

	t.Setenv("KOMIT_CONFIG", "/custom.toml")
	if got, explicit := configPath(); got != "/custom.toml" || !explicit {
		t.Errorf("KOMIT_CONFIG = %q, %v", got, explicit)
	}
}

func TestLoadConfigMissingExplicitFile(t *testing.T) {
	isolateConfig(t)
	t.Setenv("KOMIT_CONFIG", filepath.Join(t.TempDir(), "missing.toml"))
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

func TestValidate(t *testing.T) {
	tests := []struct {
		name string
		cfg  config
		want string
	}{
		{"all set", config{BaseURL: "http://h", Model: "m"}, ""},
		{"both missing, no path", config{}, "KOMIT_BASE_URL and KOMIT_MODEL not set"},
		{"model missing", config{BaseURL: "http://h", Path: "/p"}, "KOMIT_MODEL not set (or model in /p)"},
		{"base URL missing", config{Model: "m", Path: "/p"}, "KOMIT_BASE_URL not set (or base_url in /p)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.cfg.validate()
			got := ""
			if err != nil {
				got = err.Error()
			}
			if got != tt.want {
				t.Errorf("validate() = %q, want %q", got, tt.want)
			}
		})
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
		{"api_key_env, world-readable", configBody(map[string]string{"api_key_env": "CUSTOM_KEY"}), 0o644, false},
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

func TestKeyEnvWarning(t *testing.T) {
	if w := (config{}).keyEnvWarning(); w != "" {
		t.Errorf("no UnsetKeyEnv: warning = %q, want empty", w)
	}
	if w := (config{UnsetKeyEnv: "CUSTOM_KEY"}).keyEnvWarning(); !strings.Contains(w, "CUSTOM_KEY") {
		t.Errorf("warning = %q, want it to name CUSTOM_KEY", w)
	}
}
