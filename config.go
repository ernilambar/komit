package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)

// --- config file format: the only TOML-specific code ---

const configFileName = "config.toml"

// fileConfig is the config file. All keys are optional.
type fileConfig struct {
	BaseURL         string `toml:"base_url"`
	Model           string `toml:"model"`
	APIKey          string `toml:"api_key"`
	APIKeyEnv       string `toml:"api_key_env"`
	ReasoningEffort string `toml:"reasoning_effort"`
	Count           *int   `toml:"count"`
	Push            *bool  `toml:"push"`
}

// validate checks settings whose valid range is narrower than their type.
func (fc fileConfig) validate() error {
	if fc.APIKey != "" && fc.APIKeyEnv != "" {
		return errors.New("set only one of api_key and api_key_env")
	}
	if fc.APIKeyEnv != "" && !isEnvName(fc.APIKeyEnv) {
		return fmt.Errorf("api_key_env must be an environment variable name such as OPENAI_API_KEY, got %q", fc.APIKeyEnv)
	}
	if fc.Count != nil && (*fc.Count < 1 || *fc.Count > maxCount) {
		return fmt.Errorf("count must be 1 or %d, got %d", maxCount, *fc.Count)
	}
	return nil
}

// isEnvName reports whether s is a portable environment variable name:
// letters, digits and underscores, not starting with a digit.
func isEnvName(s string) bool {
	for i, r := range s {
		switch {
		case r == '_', r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z':
		case r >= '0' && r <= '9' && i > 0:
		default:
			return false
		}
	}
	return true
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
		noun := "key"
		if len(keys) > 1 {
			noun = "keys"
		}
		return fileConfig{}, fmt.Errorf("unknown %s %s", noun, strings.Join(keys, ", "))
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
	// Count is the number of subject candidates.
	Count int
	// Push reports whether to push after committing.
	Push bool

	// Path is the config file consulted; empty when no path could be resolved.
	Path string
	// FileFound reports whether the file at Path exists.
	FileFound bool
	// FileExposed reports whether the file holds api_key and is readable by
	// group or others.
	FileExposed bool
	// UnsetKeyEnv is the variable named by api_key_env when it is empty and
	// no other source supplied the key.
	UnsetKeyEnv string
	// Sources maps each resolved env name, plus "count" and "push", to "env",
	// "file", or "env NAME" for a key read via api_key_env.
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
		Count:       1,
		Push:        true,
	}
	if err := file.validate(); err != nil {
		return config{}, fmt.Errorf("config file %s: %w", path, err)
	}
	if file.Count != nil {
		cfg.Count = *file.Count
		cfg.Sources["count"] = "file"
	}
	if file.Push != nil {
		cfg.Push = *file.Push
		cfg.Sources["push"] = "file"
	}
	cfg.BaseURL = strings.TrimRight(cfg.resolve("KOMIT_BASE_URL", file.BaseURL), "/")
	cfg.Model = cfg.resolve("KOMIT_MODEL", file.Model)
	cfg.APIKey = cfg.resolveAPIKey(file)
	cfg.ReasoningEffort = cfg.resolve("KOMIT_REASONING_EFFORT", file.ReasoningEffort)
	return cfg, nil
}

// resolveAPIKey resolves KOMIT_API_KEY, else the file's api_key, else the
// environment variable named by the file's api_key_env.
func (c *config) resolveAPIKey(file fileConfig) string {
	if v := c.resolve("KOMIT_API_KEY", file.APIKey); v != "" {
		return v
	}
	if file.APIKeyEnv != "" {
		if v := os.Getenv(file.APIKeyEnv); v != "" {
			c.Sources["KOMIT_API_KEY"] = "env " + file.APIKeyEnv
			return v
		}
		c.UnsetKeyEnv = file.APIKeyEnv
	}
	return ""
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

// exposedWarning returns the permission warning, or "" when there is none.
func (c config) exposedWarning() string {
	if !c.FileExposed {
		return ""
	}
	return "config file holds api_key and is readable by other users; run chmod 600 " + c.Path
}

// keyEnvWarning returns a warning when api_key_env names an empty variable,
// or "" when there is none.
func (c config) keyEnvWarning() string {
	if c.UnsetKeyEnv == "" {
		return ""
	}
	return "api_key_env names " + c.UnsetKeyEnv + ", which is not set; sending no API key"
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
