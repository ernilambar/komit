package app

import (
	"strings"
	"testing"

	"github.com/spf13/pflag"
)

func TestResolveSettings(t *testing.T) {
	tests := []struct {
		name                         string
		cfg                          config
		opts                         options
		countSet, pushSet, noPushSet bool
		wantCount                    int
		wantPush                     bool
	}{
		{"defaults", config{Count: 1, Push: true}, options{}, false, false, false, 1, true},
		{"file values", config{Count: 2, Push: false}, options{}, false, false, false, 2, false},
		{"count flag wins", config{Count: 2, Push: true}, options{count: 1}, true, false, false, 1, true},
		{"yes forces one", config{Count: 2, Push: true}, options{yes: true}, false, false, false, 1, true},
		{"yes ignored in dry run", config{Count: 2, Push: true}, options{yes: true, dryRun: true}, false, false, false, 2, true},
		{"push flag wins", config{Count: 1, Push: false}, options{push: true}, false, true, false, 1, true},
		{"no-push wins", config{Count: 1, Push: true}, options{noPush: true}, false, false, true, 1, false},
		{"no-push false wins", config{Count: 1, Push: false}, options{noPush: false}, false, false, true, 1, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			count, push := resolveSettings(tt.cfg, tt.opts, tt.countSet, tt.pushSet, tt.noPushSet)
			if count != tt.wantCount || push != tt.wantPush {
				t.Errorf("resolveSettings = %d, %v; want %d, %v", count, push, tt.wantCount, tt.wantPush)
			}
		})
	}
}

func TestValidateFlags(t *testing.T) {
	tests := []struct {
		name                         string
		opts                         options
		countSet, pushSet, noPushSet bool
		wantErr                      string
	}{
		{"defaults", options{count: 1}, false, false, false, ""},
		{"count flag", options{count: 2}, true, false, false, ""},
		{"conflicting push flags", options{count: 1}, false, true, true, "--push and --no-push cannot be combined"},
		{"count zero", options{count: 0}, true, false, false, "-n must be 1 or 2, got 0"},
		{"count negative", options{count: -1}, true, false, false, "-n must be 1 or 2, got -1"},
		{"count too high", options{count: 3}, true, false, false, "-n must be 1 or 2, got 3"},
		{"yes with multiple", options{count: 2, yes: true}, true, false, false, "-y commits a single subject"},
		{"yes with multiple in dry run", options{count: 2, yes: true, dryRun: true}, true, false, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateFlags(tt.opts, tt.countSet, tt.pushSet, tt.noPushSet)
			if tt.wantErr == "" {
				if err != nil {
					t.Errorf("validateFlags = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("validateFlags = %v, want containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestUsageText(t *testing.T) {
	fs := pflag.NewFlagSet("komit", pflag.ContinueOnError)
	fs.BoolP("all", "a", false, "stage all changes")
	fs.Bool("no-push", false, "commit without pushing")
	fs.IntP("count", "n", 2, "number of candidates")

	got := usageText(fs)
	if strings.Contains(got, "[=true|false]") {
		t.Errorf("usageText keeps pflag's optional-bool suffix:\n%s", got)
	}

	want := strings.Join([]string{
		"  -a, --all        stage all changes",
		"  -n, --count int  number of candidates (default 2)",
		"      --no-push    commit without pushing",
		"",
	}, "\n")
	if got != want {
		t.Errorf("usageText mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
}

func TestResultLines(t *testing.T) {
	tests := []struct {
		name string
		got  string
		want string
	}{
		{"commit with hash", commitResult("abc1234", "Fix login validation", false), "✓ Committed [abc1234] Fix login validation"},
		{"commit without hash", commitResult("", "Fix login validation", false), "✓ Committed Fix login validation"},
		{"push with target", pushResult("main", "origin/main", false), "✓ Pushed main → origin/main"},
		{"push without target", pushResult("main", "", false), "✓ Pushed main"},
		{"push without branch", pushResult("", "", false), "✓ Pushed"},
		{"colored push", pushResult("main", "origin/main", true), ansiGreen + "✓" + ansiReset + " Pushed main → origin/main"},
		{"colored commit", commitResult("abc1234", "Fix login validation", true), ansiGreen + "✓" + ansiReset + " Committed [" + ansiCyan + "abc1234" + ansiReset + "] Fix login validation"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.got != tt.want {
				t.Errorf("got %q, want %q", tt.got, tt.want)
			}
		})
	}
}
