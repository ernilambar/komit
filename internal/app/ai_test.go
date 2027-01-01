package app

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestSystemPrompt guards the whole-diff rule, which stops the model from
// returning one subject per part of the diff, and the per-count output roles.
func TestSystemPrompt(t *testing.T) {
	tests := []struct {
		n       int
		want    []string
		notWant []string
	}{
		{1, []string{"Describe the diff as a whole", "never more than 72", "State only what the diff shows", `marked "truncated"`, "Files listed without a diff", "Name a file only when", "Author-provided context", "Return one subject, nothing else."}, []string{"different verb"}},
		{2, []string{"Describe the diff as a whole", "never more than 72", "State only what the diff shows", `marked "truncated"`, "Files listed without a diff", "Name a file only when", "Author-provided context", "Return exactly 2 subjects", "names the component and what the code now does", "starts with a different verb"}, []string{"Vary wording"}},
	}
	for _, tt := range tests {
		prompt := systemPrompt(tt.n)
		for _, want := range tt.want {
			if !strings.Contains(prompt, want) {
				t.Errorf("systemPrompt(%d) is missing %q", tt.n, want)
			}
		}
		for _, notWant := range tt.notWant {
			if strings.Contains(prompt, notWant) {
				t.Errorf("systemPrompt(%d) contains %q", tt.n, notWant)
			}
		}
	}
}

func TestSuggestSubjectsEmptyReply(t *testing.T) {
	tests := []struct {
		name         string
		finishReason string
		want         error
	}{
		{"stop", "stop", errNoSubjects},
		{"token limit", "length", errTokenLimit},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":""},"finish_reason":"` + tt.finishReason + `"}]}`))
			}))
			defer srv.Close()

			_, err := suggestSubjects(config{BaseURL: srv.URL, Model: "m"}, "diff", 2, nil, "")
			if err != tt.want {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			if !errors.Is(err, errNoSubjects) {
				t.Fatalf("err = %v, want it to wrap errNoSubjects", err)
			}
		})
	}
}

func TestSuggestSubjectsRejectsTruncatedReply(t *testing.T) {
	tests := []struct {
		name    string
		content string
	}{
		{"partial final line", "Add parser\nCache the"},
		{"complete lines", "Add parser\nCache model list"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := json.Marshal(map[string]any{
					"choices": []any{map[string]any{
						"message":       map[string]any{"role": "assistant", "content": tt.content},
						"finish_reason": "length",
					}},
				})
				if err != nil {
					t.Error(err)
					return
				}
				_, _ = w.Write(body)
			}))
			defer srv.Close()

			subjects, err := suggestSubjects(config{BaseURL: srv.URL, Model: "m"}, "diff", 2, nil, "")
			if err != errTokenLimit {
				t.Fatalf("err = %v, want %v", err, errTokenLimit)
			}
			if !errors.Is(err, errNoSubjects) {
				t.Fatalf("err = %v, want it to wrap errNoSubjects", err)
			}
			if subjects != nil {
				t.Fatalf("subjects = %q, want nil", subjects)
			}
		})
	}
}

func TestChatCompletionDropsRejectedParams(t *testing.T) {
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		bodies = append(bodies, body)
		switch {
		case body["max_tokens"] != nil:
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"Unsupported parameter: 'max_tokens' is not supported with this model."}}`))
		case body["temperature"] != nil:
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"Unsupported value: 'temperature' does not support 0 with this model."}}`))
		case body["reasoning_effort"] != nil:
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":{"message":"Unsupported value: 'reasoning_effort' does not support 'none' with this model."}}`))
		default:
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"Add parser"},"finish_reason":"stop"}]}`))
		}
	}))
	defer srv.Close()

	subjects, err := suggestSubjects(config{BaseURL: srv.URL, Model: "m", ReasoningEffort: "none"}, "diff", 1, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(subjects) != 1 || subjects[0] != "Add parser" {
		t.Fatalf("subjects = %q", subjects)
	}
	if len(bodies) != 4 {
		t.Fatalf("requests = %d, want 4", len(bodies))
	}
	if bodies[3]["max_completion_tokens"] != float64(maxResponseTokens) {
		t.Errorf("max_completion_tokens = %v, want %d", bodies[3]["max_completion_tokens"], maxResponseTokens)
	}
}

func TestChatCompletionKeepsOtherErrors(t *testing.T) {
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"bad model"}`))
	}))
	defer srv.Close()

	if _, err := suggestSubjects(config{BaseURL: srv.URL, Model: "m"}, "diff", 1, nil, ""); err == nil {
		t.Fatal("want error")
	}
	if requests != 1 {
		t.Fatalf("requests = %d, want 1", requests)
	}
}

// TestGenerateSubjectsHint guards where author guidance lands: trimmed at the
// end of the user message, before any rejected subjects, and omitted when blank.
func TestGenerateSubjectsHint(t *testing.T) {
	tests := []struct {
		name     string
		hint     string
		rejected []string
		want     []string
		notWant  []string
	}{
		{
			name:    "blank omitted",
			hint:    " \n\t",
			want:    []string{"diff"},
			notWant: []string{"Author-provided context"},
		},
		{
			name:    "provided and trimmed",
			hint:    "  main change is the parser \n",
			want:    []string{"diff\n\nAuthor-provided context (use for intent and naming; output rules still apply):\nmain change is the parser"},
			notWant: []string{"parser \n"},
		},
		{
			name:     "kept on regenerate",
			hint:     "main change is the parser",
			rejected: []string{"Update code"},
			want: []string{
				"main change is the parser\n\nThe user rejected these subjects; write different ones:\nUpdate code",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var body chatRequest
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"Add parser"},"finish_reason":"stop"}]}`))
			}))
			defer srv.Close()

			if _, _, err := generateSubjects(config{BaseURL: srv.URL, Model: "m"}, "diff", 1, tt.rejected, tt.hint); err != nil {
				t.Fatal(err)
			}
			if len(body.Messages) != 2 {
				t.Fatalf("messages = %d, want 2", len(body.Messages))
			}
			user := body.Messages[1].Content
			for _, want := range tt.want {
				if !strings.Contains(user, want) {
					t.Errorf("user message is missing %q:\n%s", want, user)
				}
			}
			for _, notWant := range tt.notWant {
				if strings.Contains(user, notWant) {
					t.Errorf("user message contains %q:\n%s", notWant, user)
				}
			}
		})
	}
}
