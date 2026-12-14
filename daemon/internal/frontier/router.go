package frontier

import (
	"fmt"
	"strings"
)

// RouteDecision represents the model routing selection.
type RouteDecision struct {
	Model    string `json:"model"`
	Provider string `json:"provider"`
	Tier     string `json:"tier"` // "fast", "balanced", "frontier"
	Reason   string `json:"reason"`
}

func inferProvider(model string) string {
	m := strings.ToLower(model)
	switch {
	case strings.HasPrefix(m, "gpt-") || strings.HasPrefix(m, "o1") || strings.HasPrefix(m, "o3") || strings.HasPrefix(m, "chatgpt"):
		return "openai"
	case strings.HasPrefix(m, "claude-"):
		return "anthropic"
	case strings.HasPrefix(m, "gemini-"):
		return "google"
	case strings.HasPrefix(m, "deepseek-"):
		return "deepseek"
	case strings.HasPrefix(m, "ollama:") || strings.Contains(m, "llama") || strings.Contains(m, "mistral") || strings.Contains(m, "qwen"):
		return "ollama"
	case strings.Contains(m, "/"):
		parts := strings.SplitN(m, "/", 2)
		return parts[0]
	default:
		return "auto"
	}
}

// SelectModelForTask chooses an appropriate model tier based on task kind and prompt cues.
func SelectModelForTask(taskKind string, prompt string, primaryModel string, fastModel string) RouteDecision {
	normalizedKind := strings.ToLower(strings.TrimSpace(taskKind))
	lowerPrompt := strings.ToLower(prompt)

	if normalizedKind == "" {
		switch {
		case strings.Contains(lowerPrompt, "explore") || strings.Contains(lowerPrompt, "quick scan") || strings.Contains(lowerPrompt, "find files") || strings.Contains(lowerPrompt, "search") || strings.Contains(lowerPrompt, "list files"):
			normalizedKind = "explore"
		case strings.Contains(lowerPrompt, "summarize") || strings.Contains(lowerPrompt, "recap") || strings.Contains(lowerPrompt, "compact") || strings.Contains(lowerPrompt, "overview"):
			normalizedKind = "summarize"
		case strings.Contains(lowerPrompt, "architect") || strings.Contains(lowerPrompt, "system design") || strings.Contains(lowerPrompt, "blueprint"):
			normalizedKind = "architect"
		case strings.Contains(lowerPrompt, "security") || strings.Contains(lowerPrompt, "duel") || strings.Contains(lowerPrompt, "vulnerability") || strings.Contains(lowerPrompt, "exploit"):
			normalizedKind = "security_duel"
		case strings.Contains(lowerPrompt, "critic") || strings.Contains(lowerPrompt, "review") || strings.Contains(lowerPrompt, "audit"):
			normalizedKind = "critic"
		default:
			normalizedKind = "implement"
		}
	}

	if (normalizedKind == "explore" || normalizedKind == "summarize") && fastModel != "" {
		return RouteDecision{
			Model:    fastModel,
			Provider: inferProvider(fastModel),
			Tier:     "fast",
			Reason:   fmt.Sprintf("Low latency fast model selected for %s task.", normalizedKind),
		}
	}

	return RouteDecision{
		Model:    primaryModel,
		Provider: inferProvider(primaryModel),
		Tier:     "frontier",
		Reason:   fmt.Sprintf("Frontier high-reasoning model required for %s task.", normalizedKind),
	}
}

// RouteModelForStep is an alias for SelectModelForTask.
func RouteModelForStep(taskKind string, prompt string, primaryModel string, fastModel string) RouteDecision {
	return SelectModelForTask(taskKind, prompt, primaryModel, fastModel)
}
