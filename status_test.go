package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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

func TestRunStatusWithoutModelsEndpoint(t *testing.T) {
	isolateConfig(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/models" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"OK"},"finish_reason":"stop"}]}`))
	}))
	defer srv.Close()
	t.Setenv("KOMIT_BASE_URL", srv.URL)
	t.Setenv("KOMIT_MODEL", "m")

	out := captureStdout(t, func() {
		if got := runStatus(nil); got != 0 {
			t.Errorf("runStatus() = %d, want 0", got)
		}
	})
	for _, want := range []string{"Model check skipped", "Generation works"} {
		if !strings.Contains(out, want) {
			t.Errorf("output %q does not contain %q", out, want)
		}
	}
}

func TestCheckModels(t *testing.T) {
	tests := []struct {
		name    string
		code    int
		body    string
		apiKey  string
		want    []string
		notWant []string
	}{
		{
			name:    "no models endpoint",
			code:    http.StatusNotFound,
			body:    `{"error":"not found"}`,
			want:    []string{"Server reachable", "Model check skipped", "HTTP 404"},
			notWant: []string{"Server check failed", "API key"},
		},
		{
			name: "models method not allowed",
			code: http.StatusMethodNotAllowed,
			want: []string{"Model check skipped", "HTTP 405"},
		},
		{
			name: "key required",
			code: http.StatusUnauthorized,
			want: []string{"API key required", "KOMIT_API_KEY", "401"},
		},
		{
			name:    "key rejected",
			code:    http.StatusForbidden,
			apiKey:  "sk-test",
			want:    []string{"API key rejected", "403"},
			notWant: []string{"API key required"},
		},
		{
			name: "model available",
			code: http.StatusOK,
			body: `{"data":[{"id":"m"}]}`,
			want: []string{"Server reachable", "Model available"},
		},
		{
			name: "model not listed",
			code: http.StatusOK,
			body: `{"data":[{"id":"other"}]}`,
			want: []string{"Model not listed"},
		},
		{
			name: "server error",
			code: http.StatusInternalServerError,
			want: []string{"Server check failed", "500"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if got, want := r.Header.Get("Authorization"), "Bearer "+tt.apiKey; tt.apiKey != "" && got != want {
					t.Errorf("Authorization = %q, want %q", got, want)
				}
				w.WriteHeader(tt.code)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer srv.Close()

			out := captureStdout(t, func() {
				checkModels(config{BaseURL: srv.URL, Model: "m", APIKey: tt.apiKey})
			})
			for _, want := range tt.want {
				if !strings.Contains(out, want) {
					t.Errorf("output %q does not contain %q", out, want)
				}
			}
			for _, notWant := range tt.notWant {
				if strings.Contains(out, notWant) {
					t.Errorf("output %q contains %q", out, notWant)
				}
			}
		})
	}
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	defer func() { os.Stdout = old }()
	fn()
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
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
