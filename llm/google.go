package llm

import (
	"context"
	"errors"
	"strings"

	"google.golang.org/genai"
)

type googleProvider struct {
	name        string
	client      *genai.Client
	forceEffort bool
}

func newGoogle(name string, opts Options) (Provider, error) {
	cfg := &genai.ClientConfig{
		APIKey:  opts.APIKey,
		Backend: genai.BackendGeminiAPI,
	}
	if opts.HTTPClient != nil {
		cfg.HTTPClient = opts.HTTPClient
	}

	client, err := genai.NewClient(context.Background(), cfg)
	if err != nil {
		return nil, err
	}
	return &googleProvider{name: name, client: client, forceEffort: opts.ForceEffort}, nil
}

func (p *googleProvider) Name() string {
	return p.name
}

func (p *googleProvider) contents(req Request) []*genai.Content {
	if len(req.Image) > 0 {
		return []*genai.Content{
			genai.NewContentFromParts([]*genai.Part{
				genai.NewPartFromBytes(req.Image, req.ImageMIME),
				genai.NewPartFromText(req.Prompt),
			}, ""),
		}
	}
	return genai.Text(req.Prompt)
}

func (p *googleProvider) config(req Request) *genai.GenerateContentConfig {
	cfg := &genai.GenerateContentConfig{}
	if req.System != "" {
		cfg.SystemInstruction = genai.NewContentFromParts([]*genai.Part{genai.NewPartFromText(req.System)}, "")
	}
	if req.MaxTokens > 0 {
		cfg.MaxOutputTokens = int32(req.MaxTokens)
	}
	if req.Temperature != nil {
		temp := float32(*req.Temperature)
		cfg.Temperature = &temp
	}
	if req.Effort != "" && p.SupportsEffort(req.Model) {
		if level := thinkingLevel(req.Effort); level != "" {
			cfg.ThinkingConfig = &genai.ThinkingConfig{ThinkingLevel: level}
		}
	}
	return cfg
}

// thinkingLevel 把通用档位映射成 Gemini 的 thinking_level，未知档位返回空串。
func thinkingLevel(effort string) genai.ThinkingLevel {
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case EffortMinimal:
		return genai.ThinkingLevelMinimal
	case EffortLow:
		return genai.ThinkingLevelLow
	case EffortMedium:
		return genai.ThinkingLevelMedium
	case EffortHigh:
		return genai.ThinkingLevelHigh
	}
	return ""
}

func (p *googleProvider) Generate(ctx context.Context, req Request) (string, error) {
	resp, err := p.client.Models.GenerateContent(ctx, req.Model, p.contents(req), p.config(req))
	if err != nil {
		return "", err
	}
	if resp == nil {
		return "", errors.New("empty response from model")
	}
	return strings.TrimSpace(resp.Text()), nil
}

func (p *googleProvider) Stream(ctx context.Context, req Request, onDelta func(string)) error {
	for result, err := range p.client.Models.GenerateContentStream(ctx, req.Model, p.contents(req), p.config(req)) {
		if err != nil {
			return err
		}
		if result == nil {
			continue
		}
		if text := result.Text(); text != "" {
			onDelta(text)
		}
	}
	return nil
}

func (p *googleProvider) SupportsImage(model string) bool {
	return strings.HasPrefix(strings.ToLower(model), "gemini-")
}

// SupportsEffort 返回该模型是否支持 thinking_level。
//
// Gemini 3 及以后才有 thinking_level；2.x 走 thinking_budget，这里不做映射。
func (p *googleProvider) SupportsEffort(model string) bool {
	if p.forceEffort {
		return true
	}
	m := strings.ToLower(strings.TrimSpace(model))
	return strings.HasPrefix(m, "gemini-3") || strings.HasPrefix(m, "gemini-4")
}
