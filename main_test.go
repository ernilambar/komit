package main

import (
	"strings"
	"testing"

	"github.com/spf13/pflag"
)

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
