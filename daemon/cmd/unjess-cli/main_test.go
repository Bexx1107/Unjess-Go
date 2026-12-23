package main

import "testing"

func TestNormalizeCLIProvider(t *testing.T) {
	cases := map[string]string{
		"gemini":       "google",
		"GOOGLE":       "google",
		"ollama-cloud": "ollama-api",
		"llama.cpp":    "llamacpp",
		"lm-studio":    "lmstudio",
		"openai":       "openai",
		"anthropic":    "anthropic",
		"groq":         "groq",
	}
	for in, want := range cases {
		if got := normalizeCLIProvider(in); got != want {
			t.Errorf("normalizeCLIProvider(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIsKnownPositionalCommand(t *testing.T) {
	for _, cmd := range []string{"model", "models", "budget", "price", "goal", "plan", "skill", "skills", "web", "rollback", "schedule"} {
		if !isKnownPositionalCommand(cmd) {
			t.Errorf("expected %q to be recognized as positional command", cmd)
		}
	}
	for _, prompt := range []string{"explain", "fix", "hello", "write"} {
		if isKnownPositionalCommand(prompt) {
			t.Errorf("did not expect %q to be treated as positional slash command", prompt)
		}
	}
}
