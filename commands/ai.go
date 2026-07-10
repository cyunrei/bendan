package commands

import (
	"context"
	"html"
	"log"
	"regexp"
	"strings"
	"sync"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	. "github.com/sxyazi/bendan/utils"
	"google.golang.org/genai"
)

const SystemPrompt = "输出无格式的纯文本："

var reAI = regexp.MustCompile(`(?mi)^/ai\b\s+([\s\S]+)`)

// AI 触发方式：
//
//	/ai <问题>            直接向 AI 提问
//	引用消息 + /ai <指令>  把被引用消息的文本/标题与指令一起发给 AI
func AI(msg *tgbotapi.Message) bool {
	matches := reAI.FindStringSubmatch(msg.Text)
	if len(matches) < 2 {
		return false
	}

	prompt := SystemPrompt + strings.TrimSpace(matches[1])
	if prompt == "" {
		return false
	}

	if msg.ReplyToMessage != nil {
		quoted := strings.TrimSpace(msg.ReplyToMessage.Text)
		if quoted == "" {
			quoted = strings.TrimSpace(msg.ReplyToMessage.Caption)
		}
		if quoted != "" {
			prompt = quoted + "\n\n---\n\n" + prompt
		}
	}

	sent := ReplyText(msg, "Thinking…")
	if sent == nil {
		return true
	}

	streamAI(sent, prompt)
	return true
}

func streamAI(sent *tgbotapi.Message, prompt string) {
	ctx := context.Background()

	apiKey := Config("ai_api_key")
	if apiKey == "" {
		EditText(sent, "AI_API_KEY 未配置")
		return
	}
	model := Config("ai_model")
	if model == "" {
		model = "gemini-3.5-flash"
	}

	client, err := genai.NewClient(ctx, &genai.ClientConfig{
		APIKey:  apiKey,
		Backend: genai.BackendGeminiAPI,
	})
	if err != nil {
		EditText(sent, "请求失败："+html.EscapeString(err.Error()))
		return
	}

	var (
		mu          sync.Mutex
		buf         strings.Builder
		streamErrCh = make(chan error, 1)
		doneCh      = make(chan struct{})
	)

	go func() {
		defer close(doneCh)
		for result, err := range client.Models.GenerateContentStream(ctx, model, genai.Text(prompt), nil) {
			if err != nil {
				streamErrCh <- err
				return
			}
			if result == nil {
				continue
			}
			mu.Lock()
			buf.WriteString(result.Text())
			mu.Unlock()
		}
	}()

	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()

	var lastSent string
	flush := func() {
		mu.Lock()
		text := truncateForTelegram(buf.String())
		mu.Unlock()
		if text == "" || text == lastSent {
			return
		}
		if EditText(sent, html.EscapeString(text)) {
			lastSent = text
		}
	}

	for {
		select {
		case <-doneCh:
			flush()
			select {
			case err := <-streamErrCh:
				log.Println("AI stream failed:", err)
				mu.Lock()
				partial := truncateForTelegram(buf.String())
				mu.Unlock()
				if partial == "" {
					EditText(sent, "请求失败："+html.EscapeString(err.Error()))
				} else {
					EditText(sent, html.EscapeString(partial)+"\n\n[请求失败："+html.EscapeString(err.Error())+"]")
				}
			default:
			}
			return
		case <-ticker.C:
			flush()
		}
	}
}

// truncateForTelegram 按 rune 计数裁短，避免切断多字节字符（中文/emoji）。
func truncateForTelegram(s string) string {
	const max = 3800
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "…"
}
