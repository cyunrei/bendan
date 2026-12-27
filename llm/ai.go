// Package llm 提供与厂商无关的最小 AI 接入抽象：
// 同一套 Request 既可以交给 Google Gemini，也可以交给任意 OpenAI 兼容端点。
package llm

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Request 描述一次与具体厂商无关的生成请求。
type Request struct {
	// Model 为厂商侧的模型名。
	Model string
	// System 为系统提示词，留空则不发送。
	System string
	// Prompt 为用户文本。
	Prompt string
	// Image 为可选的图片原始字节，ImageMIME 为其 MIME 类型。
	Image     []byte
	ImageMIME string
	// MaxTokens 为最大输出 token 数，0 表示不限制。
	MaxTokens int
	// Temperature 为采样温度，nil 表示使用服务端默认值。
	Temperature *float64
	// Effort 为推理强度（EffortMinimal / EffortLow / EffortMedium / EffortHigh），
	// 留空表示不发送；模型不支持时 provider 会忽略它。
	Effort string
}

// Provider 是与厂商无关的最小接口。
type Provider interface {
	// Name 返回 provider 名称。
	Name() string
	// Generate 一次性生成完整文本。
	Generate(ctx context.Context, req Request) (string, error)
	// Stream 流式生成文本，每收到一段增量就回调 onDelta。
	Stream(ctx context.Context, req Request, onDelta func(string)) error
	// SupportsImage 返回该模型是否可以直接接收图片输入。
	SupportsImage(model string) bool
	// SupportsEffort 返回该模型是否支持推理强度参数。
	SupportsEffort(model string) bool
}

// Options 为构造 Provider 所需的参数。
type Options struct {
	// Name 为 provider 名称：google（或 gemini / genai）走 Google，
	// 其余名称一律按 OpenAI 兼容协议处理。
	Name   string
	APIKey string
	// BaseURL 仅对 OpenAI 兼容 provider 生效，留空则使用官方地址。
	BaseURL string
	// HTTPClient 可选，留空则使用 NewHTTPClient()。
	HTTPClient *http.Client
	// ForceEffort 为 true 时，即使模型不在已知支持列表里也发送 Effort，
	// 用于第三方推理模型（如 deepseek-reasoner）。
	ForceEffort bool
}

const (
	// ProviderGoogle 为 Google Gemini 的 provider 名称。
	ProviderGoogle = "google"

	// 推理强度档位。不同厂商的取值不同，由各 provider 自行映射。
	EffortMinimal = "minimal"
	EffortLow     = "low"
	EffortMedium  = "medium"
	EffortHigh    = "high"

	defaultOpenAIBaseURL = "https://api.openai.com/v1"

	defaultGoogleModel       = "gemini-3.5-flash"
	defaultGoogleVisionModel = "gemma-4-31b-it"
)

// ErrAPIKeyRequired 表示缺少 API Key。
var ErrAPIKeyRequired = errors.New("api key is required")

// Normalize 归一化 provider 名称（小写、去空白）。
func Normalize(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

// IsGoogle 判断该名称是否使用 Google Gemini 协议。
func IsGoogle(name string) bool {
	switch Normalize(name) {
	case ProviderGoogle, "gemini", "genai":
		return true
	}
	return false
}

// DefaultModel 返回该 provider 的默认模型；没有默认值时返回空字符串。
func DefaultModel(name string) string {
	if IsGoogle(name) {
		return defaultGoogleModel
	}
	return ""
}

// DefaultVisionModel 返回该 provider 的默认图片分析模型；没有默认值时返回空字符串。
func DefaultVisionModel(name string) string {
	if IsGoogle(name) {
		return defaultGoogleVisionModel
	}
	return ""
}

// New 按名称构造 Provider。
func New(opts Options) (Provider, error) {
	name := Normalize(opts.Name)
	if name == "" {
		return nil, errors.New("provider name is required")
	}
	if opts.APIKey == "" {
		return nil, fmt.Errorf("%w: %s", ErrAPIKeyRequired, name)
	}

	if IsGoogle(name) {
		return newGoogle(name, opts)
	}
	return newOpenAI(name, opts)
}

// NewHTTPClient 返回一个不带总超时的 HTTP 客户端：流式响应可能持续很久，
// 总超时应当交给调用方的 context 控制。
func NewHTTPClient() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.MaxIdleConns = 200
	t.MaxConnsPerHost = 10
	t.MaxIdleConnsPerHost = 10
	t.IdleConnTimeout = 5 * time.Minute

	return &http.Client{Transport: t}
}
