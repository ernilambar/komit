package main

import (
	"os"
	"testing"
)

func TestIsTTYRejectsNonTerminals(t *testing.T) {
	devNull, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer devNull.Close()

	file, err := os.CreateTemp(t.TempDir(), "not-a-tty")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	pipe, pipeW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer pipe.Close()
	defer pipeW.Close()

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
