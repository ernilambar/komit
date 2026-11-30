package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)

// --- config file format: the only TOML-specific code ---

const configFileName = "config.toml"

// configTemplate is written by "komit config edit" when the file is missing.
const configTemplate = `# komit configuration
# Environment variables (KOMIT_*) override values here.
# Edits apply on the next run. Check with: komit status

# OpenAI-compatible API base URL (required).
# Example: http://127.0.0.1:11434/v1 for Ollama
base_url = ""

# Model name (required). Example: gemma3:4b
model = ""

# API key, sent as "Authorization: Bearer <key>". Leave empty for local servers.
# Keep this file private: chmod 600
api_key = ""

# Optional. Sent as reasoning_effort, e.g. "none" to skip thinking.
reasoning_effort = ""
`

// fileConfig is the config file. All keys are optional.
type fileConfig struct {
	BaseURL         string `toml:"base_url"`
	Model           string `toml:"model"`
	APIKey          string `toml:"api_key"`
	ReasoningEffort string `toml:"reasoning_effort"`
}

// decodeConfig parses the file strictly: unknown keys are an error and empty
// input is an empty config.
func decodeConfig(r io.Reader) (fileConfig, error) {
	var fc fileConfig
	md, err := toml.NewDecoder(r).Decode(&fc)
	if err != nil {
		return fileConfig{}, err
	}
	if undecoded := md.Undecoded(); len(undecoded) > 0 {
		keys := make([]string, len(undecoded))
		for i, key := range undecoded {
			keys[i] = fmt.Sprintf("%q", key.String())
		}
		return fileConfig{}, fmt.Errorf("unknown key %s", strings.Join(keys, ", "))
	}
	return fc, nil
}

// --- end config file format ---

type config struct {
	BaseURL string
	Model   string
	APIKey  string
	// ReasoningEffort is sent as reasoning_effort when set, e.g. "none" to
	// skip thinking on reasoning models.
	ReasoningEffort string

	// Path is the config file consulted; empty when no path could be resolved.
	Path string
	// FileFound reports whether the file at Path exists.
	FileFound bool
	// FileExposed reports whether the file holds api_key and is readable by
	// group or others.
	FileExposed bool
	// Sources maps each resolved env name to "env" or "file".
	Sources map[string]string
}

// loadConfig resolves each setting from the environment, falling back to the
// config file. The file is read on every run so edits apply immediately.
func loadConfig() (config, error) {
	path, explicit := configPath()
	file, perm, found, err := readConfigFile(path, explicit)
	if err != nil {
		return config{}, err
	}
	cfg := config{
		Path:        path,
		FileFound:   found,
		FileExposed: file.APIKey != "" && perm&0o077 != 0,
		Sources:     map[string]string{},
	}
	cfg.BaseURL = strings.TrimRight(cfg.resolve("KOMIT_BASE_URL", file.BaseURL), "/")
	cfg.Model = cfg.resolve("KOMIT_MODEL", file.Model)
	cfg.APIKey = cfg.resolve("KOMIT_API_KEY", file.APIKey)
	cfg.ReasoningEffort = cfg.resolve("KOMIT_REASONING_EFFORT", file.ReasoningEffort)
	return cfg, nil
}

// resolve returns the env value if non-empty, else the file value, and records
// which one was used.
func (c *config) resolve(env, fileValue string) string {
	if v := os.Getenv(env); v != "" {
		c.Sources[env] = "env"
		return v
	}
	if fileValue != "" {
		c.Sources[env] = "file"
	}
	return fileValue
}

// configPath returns KOMIT_CONFIG (explicit), else
// $XDG_CONFIG_HOME/komit/<configFileName>, else ~/.config/komit/<configFileName>.
func configPath() (path string, explicit bool) {
	if p := os.Getenv("KOMIT_CONFIG"); p != "" {
		return p, true
	}
	if dir := os.Getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "komit", configFileName), false
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", false
	}
	return filepath.Join(home, ".config", "komit", configFileName), false
}

// readConfigFile decodes the file strictly and returns its permission bits.
// A missing file is an error only when its path was given explicitly; an
// empty file is an empty config.
func readConfigFile(path string, explicit bool) (fileConfig, fs.FileMode, bool, error) {
	var fc fileConfig
	if path == "" {
		return fc, 0, false, nil
	}
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) && !explicit {
		return fc, 0, false, nil
	}
	if err != nil {
		return fc, 0, false, fmt.Errorf("config file: %w", err)
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return fc, 0, true, fmt.Errorf("config file: %w", err)
	}
	fc, err = decodeConfig(f)
	if err != nil {
		return fc, 0, true, fmt.Errorf("config file %s: %w", path, err)
	}
	return fc, info.Mode().Perm(), true, nil
}

// runConfig implements "komit config edit": it opens the config file in the
// user's editor, creating it from the template when missing, then re-reads it.
func runConfig(args []string) int {
	if len(args) != 1 || args[0] != "edit" {
		fmt.Fprintln(os.Stderr, "usage: komit config edit")
		return 1
	}
	path, _ := configPath()
	if path == "" {
		fmt.Fprintln(os.Stderr, "komit: config file path not found")
		return 1
	}
	if err := ensureConfigFile(path); err != nil {
		fmt.Fprintln(os.Stderr, "komit:", err)
		return 1
	}
	if err := openEditor(path); err != nil {
		fmt.Fprintln(os.Stderr, "komit:", err)
		return 1
	}
	cfg, err := loadConfig()
	if err != nil {
		fmt.Fprintln(os.Stderr, "komit:", err)
		return 1
	}
	fmt.Printf("Config saved: %s\n", path)
	if w := cfg.exposedWarning(); w != "" {
		fmt.Fprintln(os.Stderr, "komit: warning:", w)
	}
	return 0
}

// ensureConfigFile creates the config file from the template when missing. The
// file may hold api_key, so it is private from the start.
func ensureConfigFile(path string) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("config file: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("config file: %w", err)
	}
	if err := os.WriteFile(path, []byte(configTemplate), 0o600); err != nil {
		return fmt.Errorf("config file: %w", err)
	}
	return nil
}

// openEditor runs the editor on path with the terminal attached, waiting for it
// to exit. It uses $VISUAL, then $EDITOR, then TextEdit on macOS.
func openEditor(path string) error {
	words := editorWords()
	cmd := exec.Command(words[0], append(words[1:], path)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("editor: %w", err)
	}
	return nil
}

// editorWords returns the editor command and its arguments. Editor values may
// carry arguments, e.g. EDITOR="code -w"; those are split on whitespace.
func editorWords() []string {
	for _, name := range []string{"VISUAL", "EDITOR"} {
		if words := strings.Fields(os.Getenv(name)); len(words) > 0 {
			return words
		}
	}
	return []string{"open", "-W", "-t"}
}

// exposedWarning returns the permission warning, or "" when there is none.
func (c config) exposedWarning() string {
	if !c.FileExposed {
		return ""
	}
	return "config file holds api_key and is readable by other users; run chmod 600 " + c.Path
}

// validate reports all missing required settings in one error.
func (c config) validate() error {
	var missing, keys []string
	if c.BaseURL == "" {
		missing = append(missing, "KOMIT_BASE_URL")
		keys = append(keys, "base_url")
	}
	if c.Model == "" {
		missing = append(missing, "KOMIT_MODEL")
		keys = append(keys, "model")
	}
	if len(missing) == 0 {
		return nil
	}
	if c.Path == "" {
		return fmt.Errorf("%s not set", strings.Join(missing, " and "))
	}
	return fmt.Errorf("%s not set (or %s in %s)", strings.Join(missing, " and "), strings.Join(keys, " and "), c.Path)
}
