package llm

import "testing"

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
