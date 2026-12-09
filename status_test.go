package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestRunStatusRejectsArgs(t *testing.T) {
	isolateConfig(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request to %s", r.URL.Path)
	}))
	defer srv.Close()
	t.Setenv("KOMIT_BASE_URL", srv.URL)
	t.Setenv("KOMIT_MODEL", "m")

	for _, args := range [][]string{{"--help"}, {"--bogus"}, {"extra"}} {
		if got := runStatus(args); got != 1 {
			t.Errorf("runStatus(%q) = %d, want 1", args, got)
		}
	}
}

func TestDescribeFile(t *testing.T) {
	path := filepath.Join("/p", configFileName)
	tests := []struct {
		name string
		cfg  config
		want string
	}{
		{"no path", config{}, "not set"},
		{"found", config{Path: path, FileFound: true}, path + " (found)"},
		{"not found", config{Path: path}, path + " (not found)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := describeFile(tt.cfg); got != tt.want {
				t.Errorf("describeFile() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestWithSource(t *testing.T) {
	if got := withSource("v", ""); got != "v" {
		t.Errorf("no source = %q, want %q", got, "v")
	}
	if got := withSource("v", "env"); got != "v (env)" {
		t.Errorf("env = %q, want %q", got, "v (env)")
	}
}

func TestOrNotSet(t *testing.T) {
	if got := orNotSet(""); got != "not set" {
		t.Errorf("empty = %q, want %q", got, "not set")
	}
	if got := orNotSet("x"); got != "x" {
		t.Errorf("value = %q, want %q", got, "x")
	}
}

func TestDescribeKey(t *testing.T) {
	tests := []struct {
		name string
		key  string
		want string
	}{
		{"empty", "", "not set"},
		{"short", "sk-12345678", "set"},
		{"at threshold", "sk-123456789", "set (sk-…6789)"},
		{"long", "sk-abcdefghijklmnop", "set (sk-…mnop)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := describeKey(tt.key); got != tt.want {
				t.Errorf("describeKey(%q) = %q, want %q", tt.key, got, tt.want)
			}
		})
	}
}
