package main

import (
	"path/filepath"
	"testing"
)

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
