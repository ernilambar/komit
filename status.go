package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"time"
)

const modelsTimeout = 5 * time.Second

// runStatus prints the configuration and checks the server, model and
// generation. It exits 0 only when generation works.
func runStatus(args []string) int {
	if len(args) > 0 {
		fmt.Fprintf(os.Stderr, "komit: unexpected argument %q\n", args[0])
		return 1
	}

	cfg, err := loadConfig()
	if err != nil {
		printCheck("✗", "Config unreadable", err.Error())
		return 1
	}

	fmt.Printf("Config     %s\n", describeFile(cfg))
	fmt.Printf("Base URL   %s\n", withSource(orNotSet(cfg.BaseURL), cfg.Sources["KOMIT_BASE_URL"]))
	fmt.Printf("Model      %s\n", withSource(orNotSet(cfg.Model), cfg.Sources["KOMIT_MODEL"]))
	fmt.Printf("API key    %s\n", withSource(describeKey(cfg.APIKey), cfg.Sources["KOMIT_API_KEY"]))
	fmt.Printf("Reasoning  %s\n", withSource(orNotSet(cfg.ReasoningEffort), cfg.Sources["KOMIT_REASONING_EFFORT"]))
	fmt.Printf("Count      %s\n", withSource(strconv.Itoa(cfg.Count), cfg.Sources["count"]))
	fmt.Printf("Push       %s\n", withSource(strconv.FormatBool(cfg.Push), cfg.Sources["push"]))
	fmt.Println()

	if w := cfg.exposedWarning(); w != "" {
		printCheck("⚠", "Config file exposed", w)
	}
	if w := cfg.keyEnvWarning(); w != "" {
		printCheck("⚠", "API key variable unset", w)
	}
	if err := cfg.validate(); err != nil {
		printCheck("✗", "Config incomplete", err.Error())
		return 1
	}

	checkModels(cfg)

	start := time.Now()
	_, _, err = chatCompletion(cfg, chatRequest{
		Model:           cfg.Model,
		Messages:        []chatMessage{{Role: "user", Content: "Reply with OK"}},
		ReasoningEffort: cfg.ReasoningEffort,
	}, requestTimeout)
	if err != nil {
		printCheck("✗", "Generation failed", err.Error())
		return 1
	}
	printCheck("✓", "Generation works", latency(start))
	return 0
}

// checkModels reports server reachability and model availability. Providers
// differ: some have no /models endpoint and some require an API key for it, so
// every failure is a warning and the generation check, which uses the same
// connection settings, decides whether komit works.
func checkModels(cfg config) {
	start := time.Now()
	data, err := apiRequest(cfg, http.MethodGet, "/models", nil, modelsTimeout)
	var statusErr *httpStatusError
	switch {
	case errors.As(err, &statusErr) && (statusErr.Code == http.StatusUnauthorized || statusErr.Code == http.StatusForbidden):
		switch {
		case cfg.UnsetKeyEnv != "":
			printCheck("⚠", "API key required", fmt.Sprintf("/models returned %d; export %s", statusErr.Code, cfg.UnsetKeyEnv))
		case cfg.APIKey == "":
			printCheck("⚠", "API key required", fmt.Sprintf("/models returned %d; set KOMIT_API_KEY, api_key, or api_key_env", statusErr.Code))
		default:
			printCheck("⚠", "API key rejected", fmt.Sprintf("/models returned %d", statusErr.Code))
		}
		return
	case errors.As(err, &statusErr) && (statusErr.Code == http.StatusNotFound || statusErr.Code == http.StatusMethodNotAllowed):
		printCheck("✓", "Server reachable", latency(start))
		printCheck("⚠", "Model check skipped", fmt.Sprintf("/models not available (HTTP %d); relying on the generation check", statusErr.Code))
		return
	case err != nil:
		printCheck("⚠", "Server check failed", err.Error())
		return
	}
	printCheck("✓", "Server reachable", latency(start))

	var models struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &models); err != nil {
		printCheck("⚠", "Model list unreadable", err.Error())
		return
	}
	for _, m := range models.Data {
		if m.ID == cfg.Model {
			printCheck("✓", "Model available", "")
			return
		}
	}
	printCheck("⚠", "Model not listed", cfg.Model+" is not in /models")
}

func printCheck(mark, label, detail string) {
	if detail == "" {
		fmt.Printf("%s %s\n", mark, label)
		return
	}
	fmt.Printf("%s %-24s%s\n", mark, label, detail)
}

func latency(start time.Time) string {
	return fmt.Sprintf("%dms", time.Since(start).Milliseconds())
}

func orNotSet(v string) string {
	if v == "" {
		return "not set"
	}
	return v
}

// describeFile shows the config file path and whether it exists.
func describeFile(cfg config) string {
	switch {
	case cfg.Path == "":
		return "not set"
	case !cfg.FileFound:
		return cfg.Path + " (not found)"
	}
	return cfg.Path + " (found)"
}

// withSource appends where a value came from, e.g. "(env)" or "(file)".
func withSource(v, source string) string {
	if source == "" {
		return v
	}
	return v + " (" + source + ")"
}

// describeKey masks the API key, showing only its prefix and last 4 chars.
func describeKey(key string) string {
	if key == "" {
		return "not set"
	}
	if len(key) < 12 {
		return "set"
	}
	return fmt.Sprintf("set (%s…%s)", key[:3], key[len(key)-4:])
}
