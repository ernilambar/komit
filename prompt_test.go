package main

import (
	"context"
	"fmt"
	"os"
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
