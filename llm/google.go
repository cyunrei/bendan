package llm

import (
	"context"
	"errors"
	"strings"

	"google.golang.org/genai"
)

type googleProvider struct {
	name   string
	client *genai.Client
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
	return &googleProvider{name: name, client: client}, nil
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
	return cfg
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
