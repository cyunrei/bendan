package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newTestOpenAI(t *testing.T, handler http.HandlerFunc) Provider {
	return newTestOpenAIWith(t, false, handler)
}

func newTestOpenAIWith(t *testing.T, forceEffort bool, handler http.HandlerFunc) Provider {
	t.Helper()

	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	p, err := New(Options{
		Name:        "openai",
		APIKey:      "test-key",
		BaseURL:     srv.URL,
		HTTPClient:  srv.Client(),
		ForceEffort: forceEffort,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return p
}

// captureBody 记录请求体并返回一段固定的成功响应。
func captureBody(t *testing.T, body *map[string]any) http.HandlerFunc {
	t.Helper()

	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("path = %q, want /chat/completions", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("Authorization = %q, want Bearer test-key", got)
		}
		if err := json.NewDecoder(r.Body).Decode(body); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`)
	}
}

func TestOpenAIGenerate(t *testing.T) {
	var body map[string]any
	p := newTestOpenAI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat/completions" {
			t.Errorf("path = %q, want /chat/completions", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-key" {
			t.Errorf("Authorization = %q, want Bearer test-key", got)
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"  hello  "}}]}`)
	})

	text, err := p.Generate(context.Background(), Request{
		Model:  "gpt-4o-mini",
		System: "sys",
		Prompt: "hi",
	})
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}
	if text != "hello" {
		t.Errorf("Generate() = %q, want %q", text, "hello")
	}
	if p.Name() != "openai" {
		t.Errorf("Name() = %q, want openai", p.Name())
	}
	if body["model"] != "gpt-4o-mini" {
		t.Errorf("model = %v, want gpt-4o-mini", body["model"])
	}

	messages, ok := body["messages"].([]any)
	if !ok || len(messages) != 2 {
		t.Fatalf("messages = %v, want 2 items", body["messages"])
	}
	system := messages[0].(map[string]any)
	if system["role"] != "system" || system["content"] != "sys" {
		t.Errorf("system message = %v", system)
	}
	user := messages[1].(map[string]any)
	if user["role"] != "user" || user["content"] != "hi" {
		t.Errorf("user message = %v", user)
	}
}

func TestOpenAIStream(t *testing.T) {
	p := newTestOpenAI(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"你\"}}]}\n\n")
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"好\"}}]}\n\n")
		io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"\"}}]}\n\n")
		io.WriteString(w, "data: [DONE]\n\n")
	})

	var deltas []string
	err := p.Stream(context.Background(), Request{Model: "gpt-4o-mini", Prompt: "hi"}, func(delta string) {
		deltas = append(deltas, delta)
	})
	if err != nil {
		t.Fatalf("Stream() error = %v", err)
	}
	if got := strings.Join(deltas, ""); got != "你好" {
		t.Errorf("stream = %q, want %q", got, "你好")
	}
}

func TestOpenAIImage(t *testing.T) {
	var body map[string]any
	p := newTestOpenAI(t, captureBody(t, &body))

	if _, err := p.Generate(context.Background(), Request{
		Model:     "gpt-4o-mini",
		Prompt:    "这是什么",
		Image:     []byte{1, 2, 3},
		ImageMIME: "image/png",
	}); err != nil {
		t.Fatalf("Generate() error = %v", err)
	}

	messages, ok := body["messages"].([]any)
	if !ok || len(messages) != 1 {
		t.Fatalf("messages = %v, want 1 item", body["messages"])
	}
	user := messages[0].(map[string]any)

	parts, ok := user["content"].([]any)
	if !ok || len(parts) != 2 {
		t.Fatalf("content = %v, want 2 parts", user["content"])
	}
	text := parts[0].(map[string]any)
	if text["type"] != "text" || text["text"] != "这是什么" {
		t.Errorf("text part = %v", text)
	}
	image := parts[1].(map[string]any)
	if image["type"] != "image_url" {
		t.Errorf("image part type = %v, want image_url", image["type"])
	}
	url := image["image_url"].(map[string]any)["url"].(string)
	if !strings.HasPrefix(url, "data:image/png;base64,") {
		t.Errorf("image url = %q, want data URI", url)
	}
	if !strings.HasSuffix(url, "AQID") { // base64([]byte{1,2,3})
		t.Errorf("image url = %q, want base64 payload AQID", url)
	}
}

func TestOpenAIError(t *testing.T) {
	p := newTestOpenAI(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":{"message":"invalid api key","type":"invalid_request_error"}}`)
	})

	_, err := p.Generate(context.Background(), Request{Model: "gpt-4o-mini", Prompt: "hi"})
	if err == nil {
		t.Fatal("Generate() error = nil, want error")
	}
	if !strings.Contains(err.Error(), "invalid api key") || !strings.Contains(err.Error(), "401") {
		t.Errorf("error = %q, want message and status code", err.Error())
	}
}

func TestOpenAIParams(t *testing.T) {
	temp := 0.1

	tests := []struct {
		name                 string
		model                string
		wantMaxTokens        float64
		wantCompletionTokens float64
		wantTemperature      bool
	}{
		{name: "普通模型", model: "gpt-4o-mini", wantMaxTokens: 40, wantTemperature: true},
		{name: "推理模型", model: "o3-mini", wantCompletionTokens: 40},
		{name: "gpt-5", model: "gpt-5-mini", wantCompletionTokens: 40},
		{name: "未知模型", model: "mimo-7b", wantMaxTokens: 40, wantTemperature: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var body map[string]any
			p := newTestOpenAI(t, captureBody(t, &body))

			if _, err := p.Generate(context.Background(), Request{
				Model:       tt.model,
				Prompt:      "hi",
				MaxTokens:   40,
				Temperature: &temp,
			}); err != nil {
				t.Fatalf("Generate() error = %v", err)
			}

			if got, ok := body["max_tokens"].(float64); ok != (tt.wantMaxTokens > 0) || (ok && got != tt.wantMaxTokens) {
				t.Errorf("max_tokens = %v, want %v", body["max_tokens"], tt.wantMaxTokens)
			}
			if got, ok := body["max_completion_tokens"].(float64); ok != (tt.wantCompletionTokens > 0) || (ok && got != tt.wantCompletionTokens) {
				t.Errorf("max_completion_tokens = %v, want %v", body["max_completion_tokens"], tt.wantCompletionTokens)
			}
			if _, ok := body["temperature"]; ok != tt.wantTemperature {
				t.Errorf("temperature present = %v, want %v", ok, tt.wantTemperature)
			}
		})
	}
}

func TestOpenAIEffort(t *testing.T) {
	tests := []struct {
		name   string
		model  string
		effort string
		force  bool
		want   string
	}{
		{name: "推理模型发送", model: "o3-mini", effort: "high", want: "high"},
		{name: "gpt-5 发送", model: "gpt-5-mini", effort: "medium", want: "medium"},
		{name: "普通模型不发送", model: "gpt-4o-mini", effort: "high"},
		{name: "未知档位不发送", model: "o3-mini", effort: "ultra"},
		{name: "留空不发送", model: "o3-mini"},
		{name: "gpt-6 minimal 退回 low", model: "gpt-6-sol", effort: "minimal", want: "low"},
		{name: "强制开启", model: "deepseek-reasoner", effort: "low", force: true, want: "low"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var body map[string]any
			p := newTestOpenAIWith(t, tt.force, captureBody(t, &body))

			if _, err := p.Generate(context.Background(), Request{
				Model:  tt.model,
				Prompt: "hi",
				Effort: tt.effort,
			}); err != nil {
				t.Fatalf("Generate() error = %v", err)
			}

			got, ok := body["reasoning_effort"].(string)
			if ok != (tt.want != "") || (ok && got != tt.want) {
				t.Errorf("reasoning_effort = %v, want %q", body["reasoning_effort"], tt.want)
			}
		})
	}
}

func TestOpenAISupportsEffort(t *testing.T) {
	p := &openAIProvider{name: "openai"}
	forced := &openAIProvider{name: "openai", forceEffort: true}

	tests := map[string]bool{
		"o3-mini":           true,
		"gpt-5-mini":        true,
		"gpt-6-sol":         true,
		"gpt-4o-mini":       false,
		"deepseek-reasoner": false,
		"":                  false,
	}
	for model, want := range tests {
		if got := p.SupportsEffort(model); got != want {
			t.Errorf("SupportsEffort(%q) = %v, want %v", model, got, want)
		}
	}

	if !forced.SupportsEffort("deepseek-reasoner") {
		t.Error("forceEffort should enable any model")
	}
}

func TestOpenAISupportsImage(t *testing.T) {
	p := &openAIProvider{name: "openai"}

	tests := map[string]bool{
		"gpt-4o-mini":   true,
		"gpt-4.1":       true,
		"gpt-5":         true,
		"o3-mini":       true,
		"chatgpt-4o":    true,
		"qwen2.5-vl":    true,
		"gpt-3.5-turbo": false,
		"mimo-7b":       false,
		"":              false,
	}

	for model, want := range tests {
		if got := p.SupportsImage(model); got != want {
			t.Errorf("SupportsImage(%q) = %v, want %v", model, got, want)
		}
	}
}

func TestNewValidation(t *testing.T) {
	if _, err := New(Options{Name: "openai"}); !errors.Is(err, ErrAPIKeyRequired) {
		t.Errorf("New() without api key error = %v, want ErrAPIKeyRequired", err)
	}
	if _, err := New(Options{APIKey: "k"}); err == nil {
		t.Error("New() without name error = nil, want error")
	}
}
