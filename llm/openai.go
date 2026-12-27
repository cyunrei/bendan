package llm

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"strings"

	openai "github.com/sashabaranov/go-openai"
)

type openAIProvider struct {
	name        string
	client      *openai.Client
	forceEffort bool
}

func newOpenAI(name string, opts Options) (Provider, error) {
	cfg := openai.DefaultConfig(opts.APIKey)
	if base := strings.TrimRight(strings.TrimSpace(opts.BaseURL), "/"); base != "" {
		cfg.BaseURL = base
	} else {
		cfg.BaseURL = defaultOpenAIBaseURL
	}

	if opts.HTTPClient != nil {
		cfg.HTTPClient = opts.HTTPClient
	} else {
		cfg.HTTPClient = NewHTTPClient()
	}

	return &openAIProvider{name: name, client: openai.NewClientWithConfig(cfg), forceEffort: opts.ForceEffort}, nil
}

func (p *openAIProvider) Name() string {
	return p.name
}

// isReasoningModel 判断是否为推理模型（o1 / o3 / o4 / gpt-5 / gpt-6 系列）。
// 这类模型不接受 max_tokens 与采样参数，go-openai 客户端会直接校验报错。
func isReasoningModel(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	for _, prefix := range []string{"o1", "o3", "o4", "gpt-5", "gpt-6"} {
		if strings.HasPrefix(m, prefix) {
			return true
		}
	}
	return false
}

func (p *openAIProvider) params(req Request) openai.ChatCompletionRequest {
	messages := make([]openai.ChatCompletionMessage, 0, 2)
	if req.System != "" {
		messages = append(messages, openai.ChatCompletionMessage{
			Role:    openai.ChatMessageRoleSystem,
			Content: req.System,
		})
	}

	if len(req.Image) > 0 {
		mimeType := req.ImageMIME
		if mimeType == "" {
			mimeType = "image/jpeg"
		}
		dataURI := "data:" + mimeType + ";base64," + base64.StdEncoding.EncodeToString(req.Image)

		messages = append(messages, openai.ChatCompletionMessage{
			Role: openai.ChatMessageRoleUser,
			MultiContent: []openai.ChatMessagePart{
				{Type: openai.ChatMessagePartTypeText, Text: req.Prompt},
				{Type: openai.ChatMessagePartTypeImageURL, ImageURL: &openai.ChatMessageImageURL{URL: dataURI}},
			},
		})
	} else {
		messages = append(messages, openai.ChatCompletionMessage{
			Role:    openai.ChatMessageRoleUser,
			Content: req.Prompt,
		})
	}

	request := openai.ChatCompletionRequest{
		Model:    req.Model,
		Messages: messages,
	}

	reasoning := isReasoningModel(req.Model)
	if req.MaxTokens > 0 {
		if reasoning {
			request.MaxCompletionTokens = req.MaxTokens
		} else {
			request.MaxTokens = req.MaxTokens
		}
	}
	// Temperature 为 0 时 omitempty 不会发送，正好满足推理模型“不传采样参数”的要求。
	if req.Temperature != nil && !reasoning {
		request.Temperature = float32(*req.Temperature)
	}

	if req.Effort != "" && p.SupportsEffort(req.Model) {
		request.ReasoningEffort = openAIEffort(req.Model, req.Effort)
	}

	return request
}

// openAIEffort 把通用档位映射成该模型接受的 reasoning_effort，未知档位返回空串。
func openAIEffort(model, effort string) string {
	e := strings.ToLower(strings.TrimSpace(effort))
	switch e {
	case EffortMinimal, EffortLow, EffortMedium, EffortHigh:
	default:
		return ""
	}

	// gpt-6 系列不接受 minimal（SDK 会直接校验报错），退回 low。
	if e == EffortMinimal && strings.HasPrefix(strings.ToLower(strings.TrimSpace(model)), "gpt-6") {
		return EffortLow
	}
	return e
}

func (p *openAIProvider) Generate(ctx context.Context, req Request) (string, error) {
	resp, err := p.client.CreateChatCompletion(ctx, p.params(req))
	if err != nil {
		return "", wrapOpenAIError(err)
	}
	if len(resp.Choices) == 0 {
		return "", errors.New("empty response from model")
	}
	return strings.TrimSpace(resp.Choices[0].Message.Content), nil
}

func (p *openAIProvider) Stream(ctx context.Context, req Request, onDelta func(string)) error {
	stream, err := p.client.CreateChatCompletionStream(ctx, p.params(req))
	if err != nil {
		return wrapOpenAIError(err)
	}
	defer stream.Close()

	for {
		resp, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return wrapOpenAIError(err)
		}
		for _, choice := range resp.Choices {
			if choice.Delta.Content != "" {
				onDelta(choice.Delta.Content)
			}
		}
	}
}

func (p *openAIProvider) SupportsImage(model string) bool {
	m := strings.ToLower(strings.TrimSpace(model))
	for _, prefix := range []string{"gpt-4o", "gpt-4.1", "gpt-4-turbo", "gpt-5", "gpt-6", "o1", "o3", "o4", "chatgpt-4o"} {
		if strings.HasPrefix(m, prefix) {
			return true
		}
	}
	return strings.Contains(m, "-vl")
}

// SupportsEffort 返回该模型是否支持 reasoning_effort。
func (p *openAIProvider) SupportsEffort(model string) bool {
	return p.forceEffort || isReasoningModel(model)
}

// wrapOpenAIError 把 SDK 错误整理成可以直接展示给用户的短文本。
func wrapOpenAIError(err error) error {
	var apiErr *openai.APIError
	if errors.As(err, &apiErr) {
		if apiErr.Message != "" {
			return fmt.Errorf("%s (%d)", apiErr.Message, apiErr.HTTPStatusCode)
		}
		return fmt.Errorf("HTTP %d", apiErr.HTTPStatusCode)
	}

	var reqErr *openai.RequestError
	if errors.As(err, &reqErr) {
		body := strings.TrimSpace(string(reqErr.Body))
		if len(body) > 200 {
			body = body[:200] + "…"
		}
		if body != "" {
			return fmt.Errorf("HTTP %d: %s", reqErr.HTTPStatusCode, body)
		}
		if reqErr.Err != nil {
			return fmt.Errorf("HTTP %d: %w", reqErr.HTTPStatusCode, reqErr.Err)
		}
		return fmt.Errorf("HTTP %d", reqErr.HTTPStatusCode)
	}

	return err
}
