package ai

import (
	"context"
	"reflect"
	"testing"

	"github.com/sxyazi/bendan/llm"
)

// useEnvConfig 让 utils.Config 从环境变量读取配置（等同 Vercel 环境），
// 并清空可能来自外部环境的 AI_* 变量，保证用例相互独立。
func useEnvConfig(t *testing.T) {
	t.Helper()
	t.Setenv("VERCEL", "1")
	for _, key := range []string{
		"AI_PROVIDERS", "AI_PROVIDER",
		"AI_API_KEY", "AI_MODEL", "AI_VISION_MODEL",
		"AI_GOOGLE_API_KEY", "AI_GOOGLE_MODEL", "AI_GOOGLE_VISION_MODEL",
		"AI_XIAOMI_API_KEY", "AI_XIAOMI_MODEL", "AI_XIAOMI_BASE_URL",
	} {
		t.Setenv(key, "")
	}
}

func TestAIProviders(t *testing.T) {
	tests := []struct {
		name     string
		env      map[string]string
		expected []string
	}{
		{
			name:     "未配置时默认 google",
			expected: []string{"google"},
		},
		{
			name:     "回退到 ai_provider",
			env:      map[string]string{"AI_PROVIDER": "openai"},
			expected: []string{"openai"},
		},
		{
			name:     "ai_providers 优先",
			env:      map[string]string{"AI_PROVIDERS": "google,openai", "AI_PROVIDER": "xiaomi"},
			expected: []string{"google", "openai"},
		},
		{
			name:     "归一化并去重",
			env:      map[string]string{"AI_PROVIDERS": " Google, openai ;xiaomi,OPENAI "},
			expected: []string{"google", "openai", "xiaomi"},
		},
		{
			name:     "空白列表回退默认",
			env:      map[string]string{"AI_PROVIDERS": " , "},
			expected: []string{"google"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useEnvConfig(t)
			for k, v := range tt.env {
				t.Setenv(k, v)
			}

			if got := aiProviders(); !reflect.DeepEqual(got, tt.expected) {
				t.Errorf("aiProviders() = %v, want %v", got, tt.expected)
			}
		})
	}
}

func TestAIConfig(t *testing.T) {
	useEnvConfig(t)
	t.Setenv("AI_API_KEY", "legacy-key")
	t.Setenv("AI_MODEL", "legacy-model")
	t.Setenv("AI_GOOGLE_MODEL", "google-model")
	t.Setenv("AI_XIAOMI_API_KEY", "xiaomi-key")

	tests := []struct {
		name     string
		provider string
		key      string
		expected string
	}{
		{name: "provider 专属键优先", provider: "google", key: "model", expected: "google-model"},
		{name: "google 回退旧键", provider: "google", key: "api_key", expected: "legacy-key"},
		{name: "google 旧键未配置时返回空", provider: "gemini", key: "vision_model", expected: ""},
		{name: "非 google 不回退旧键", provider: "xiaomi", key: "model", expected: ""},
		{name: "非 google 读专属键", provider: "xiaomi", key: "api_key", expected: "xiaomi-key"},
		{name: "未配置返回空", provider: "openai", key: "base_url", expected: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := aiConfig(tt.provider, tt.key); got != tt.expected {
				t.Errorf("aiConfig(%q, %q) = %q, want %q", tt.provider, tt.key, got, tt.expected)
			}
		})
	}
}

func TestAICfgRegex(t *testing.T) {
	tests := []struct {
		text  string
		arg   string
		value string
		ok    bool
	}{
		{text: "/aicfg", ok: true},
		{text: "/AICFG", ok: true},
		{text: "/aicfg@some_bot", ok: true},
		{text: "/aicfg xiaomi", arg: "xiaomi", ok: true},
		{text: "/aicfg  xiaomi  ", arg: "xiaomi", ok: true},
		{text: "/aicfg effort", arg: "effort", ok: true},
		{text: "/aicfg effort high", arg: "effort", value: "high", ok: true},
		{text: "/aicfg effort  HIGH ", arg: "effort", value: "HIGH", ok: true},
		{text: "/aicfgfoo", ok: false},
		{text: "/ai xiaomi", ok: false},
		{text: "aicfg", ok: false},
	}

	for _, tt := range tests {
		m := reAICfg.FindStringSubmatch(tt.text)
		if got := len(m) >= 3; got != tt.ok {
			t.Errorf("reAICfg match %q = %v, want %v", tt.text, got, tt.ok)
			continue
		}
		if !tt.ok {
			continue
		}
		if m[1] != tt.arg || m[2] != tt.value {
			t.Errorf("reAICfg %q = (%q, %q), want (%q, %q)", tt.text, m[1], m[2], tt.arg, tt.value)
		}
	}
}

// fakeProvider 只用来验证 effort 决策，不发起任何请求。
type fakeProvider struct {
	effort bool
}

func (fakeProvider) Name() string { return "fake" }

func (fakeProvider) Generate(context.Context, llm.Request) (string, error) { return "", nil }

func (fakeProvider) Stream(context.Context, llm.Request, func(string)) error { return nil }

func (fakeProvider) SupportsImage(string) bool { return false }

func (p fakeProvider) SupportsEffort(string) bool { return p.effort }

func TestNormalizeEffort(t *testing.T) {
	tests := map[string]string{
		"auto":    effortAuto,
		"OFF":     effortOff,
		" low ":   llm.EffortLow,
		"minimal": llm.EffortMinimal,
		"medium":  llm.EffortMedium,
		"high":    llm.EffortHigh,
		"ultra":   "",
		"":        "",
	}

	for in, want := range tests {
		if got := normalizeEffort(in); got != want {
			t.Errorf("normalizeEffort(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestEffortFor(t *testing.T) {
	supported := &aiEntry{name: "x", model: "m", provider: fakeProvider{effort: true}}
	unsupported := &aiEntry{name: "x", model: "m", provider: fakeProvider{}}

	tests := []struct {
		name  string
		entry *aiEntry
		pref  string
		want  string
	}{
		{name: "未设置按 auto", entry: supported, want: llm.EffortLow},
		{name: "auto", entry: supported, pref: effortAuto, want: llm.EffortLow},
		{name: "off", entry: supported, pref: effortOff},
		{name: "显式档位", entry: supported, pref: llm.EffortHigh, want: llm.EffortHigh},
		{name: "模型不支持", entry: unsupported, pref: llm.EffortHigh},
		{name: "provider 未配置", entry: &aiEntry{name: "x"}, pref: llm.EffortHigh},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := effortFor(tt.entry, tt.pref); got != tt.want {
				t.Errorf("effortFor(%v, %q) = %q, want %q", tt.entry, tt.pref, got, tt.want)
			}
		})
	}
}
