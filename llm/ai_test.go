package llm

import (
	"testing"

	"google.golang.org/genai"
)

func TestNormalizeAndIsGoogle(t *testing.T) {
	if got := Normalize("  OpenAI "); got != "openai" {
		t.Errorf("Normalize() = %q, want openai", got)
	}

	tests := map[string]bool{
		"google": true,
		"gemini": true,
		"GenAI":  true,
		"openai": false,
		"xiaomi": false,
		"":       false,
	}
	for name, want := range tests {
		if got := IsGoogle(name); got != want {
			t.Errorf("IsGoogle(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestDefaults(t *testing.T) {
	if got := DefaultModel("google"); got != "gemini-3.5-flash" {
		t.Errorf("DefaultModel(google) = %q", got)
	}
	if got := DefaultVisionModel("google"); got != "gemma-4-31b-it" {
		t.Errorf("DefaultVisionModel(google) = %q", got)
	}
	if got := DefaultModel("xiaomi"); got != "" {
		t.Errorf("DefaultModel(xiaomi) = %q, want empty", got)
	}
	if got := DefaultVisionModel("xiaomi"); got != "" {
		t.Errorf("DefaultVisionModel(xiaomi) = %q, want empty", got)
	}
}

func TestGoogleSupportsImage(t *testing.T) {
	p := &googleProvider{name: "google"}

	tests := map[string]bool{
		"gemini-3.5-flash": true,
		"GEMINI-2.5-pro":   true,
		"gemma-4-31b-it":   false,
		"gpt-4o-mini":      false,
		"":                 false,
	}
	for model, want := range tests {
		if got := p.SupportsImage(model); got != want {
			t.Errorf("SupportsImage(%q) = %v, want %v", model, got, want)
		}
	}
}

func TestGoogleSupportsEffort(t *testing.T) {
	p := &googleProvider{name: "google"}
	forced := &googleProvider{name: "google", forceEffort: true}

	tests := map[string]bool{
		"gemini-3.5-flash": true,
		"gemini-4-pro":     true,
		"gemini-2.5-pro":   false,
		"gemma-4-31b-it":   false,
		"":                 false,
	}
	for model, want := range tests {
		if got := p.SupportsEffort(model); got != want {
			t.Errorf("SupportsEffort(%q) = %v, want %v", model, got, want)
		}
	}

	if !forced.SupportsEffort("gemini-2.5-pro") {
		t.Error("forceEffort should enable any model")
	}
}

func TestThinkingLevel(t *testing.T) {
	tests := map[string]genai.ThinkingLevel{
		"minimal": genai.ThinkingLevelMinimal,
		"LOW":     genai.ThinkingLevelLow,
		"medium":  genai.ThinkingLevelMedium,
		" high ":  genai.ThinkingLevelHigh,
		"ultra":   "",
		"":        "",
	}
	for effort, want := range tests {
		if got := thinkingLevel(effort); got != want {
			t.Errorf("thinkingLevel(%q) = %q, want %q", effort, got, want)
		}
	}
}
