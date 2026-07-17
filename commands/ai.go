package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"log"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	. "github.com/sxyazi/bendan/utils"
	"google.golang.org/genai"
)

const systemPrompt = "输出无格式的纯文本："
const tavilyEndpoint = "https://api.tavily.com/search"

var reAI = regexp.MustCompile(`(?mi)^/ai\b\s+([\s\S]+)`)
var reAIWS = regexp.MustCompile(`(?mi)^/aiws\b\s+([\s\S]+)`)

type searchSource struct {
	Title string
	URL   string
}

func tavilySearch(query string) (string, []searchSource) {
	apiKey := Config("ai_search_api_key")
	if apiKey == "" {
		return "", nil
	}

	body, _ := json.Marshal(map[string]any{
		"query":       strings.TrimSpace(query),
		"max_results": 5,
		"topic":       "general",
	})
	req, err := http.NewRequest(http.MethodPost, tavilyEndpoint, strings.NewReader(string(body)))
	if err != nil {
		log.Println("Tavily request build failed:", err)
		return "", nil
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)

	resp, err := Client.Do(req)
	if err != nil {
		log.Println("Tavily search failed:", err)
		return "", nil
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		log.Printf("Tavily search returned %d", resp.StatusCode)
		return "", nil
	}

	var data struct {
		Results []struct {
			Title   string `json:"title"`
			URL     string `json:"url"`
			Content string `json:"content"`
		} `json:"results"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		log.Println("Tavily response parse failed:", err)
		return "", nil
	}
	if len(data.Results) == 0 {
		return "", nil
	}

	var sb strings.Builder
	sb.WriteString("以下为联网搜索结果，请基于此回答用户问题，并在引用关键事实时使用 [1][2] 等编号标注来源：\n\n")
	sources := make([]searchSource, 0, len(data.Results))
	for i, r := range data.Results {
		fmt.Fprintf(&sb, "[%d] %s\nURL: %s\n摘要: %s\n\n", i+1, r.Title, r.URL, r.Content)
		sources = append(sources, searchSource{Title: r.Title, URL: r.URL})
	}
	return sb.String(), sources
}

func formatCitations(sources []searchSource) string {
	if len(sources) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("\n\n来源：\n")
	for i, s := range sources {
		if i > 0 {
			sb.WriteString("\n")
		}
		fmt.Fprintf(&sb, `[%d] <a href="%s">%s</a>`, i+1, s.URL, s.Title)
	}
	return sb.String()
}

func cleanReformulation(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if i := strings.IndexAny(raw, "\n"); i > 0 {
		raw = raw[:i]
	}
	raw = strings.TrimSpace(raw)
	for _, p := range []string{"- ", "* ", "• ", "· "} {
		if after, ok := strings.CutPrefix(raw, p); ok {
			raw = after
			break
		}
	}
	if len(raw) >= 2 {
		first, last := raw[0], raw[len(raw)-1]
		if (first == '"' && last == '"') || (first == '`' && last == '`') {
			raw = raw[1 : len(raw)-1]
		}
	}
	if len(raw) > 0 {
		switch raw[len(raw)-1] {
		case '.', ',':
			raw = raw[:len(raw)-1]
		}
	}
	return strings.TrimSpace(raw)
}

func reformulateQuery(ctx context.Context, client *genai.Client, query string) string {
	prompt := "为以下用户提问生成最适合 Tavily 联网搜索的关键词（仅返回关键词本身，不要标点、不要任何解释或前后缀）：\n\n" + query
	temp := float32(0)
	resp, err := client.Models.GenerateContent(ctx,
		"gemma-4-31b-it",
		genai.Text(prompt),
		&genai.GenerateContentConfig{
			MaxOutputTokens: 40,
			Temperature:     &temp,
		},
	)
	if err != nil || resp == nil {
		return ""
	}
	return cleanReformulation(resp.Text())
}

// AI 触发方式：
//
//	/ai <问题>            直接向 AI 提问
//	引用消息 + /ai <指令>  把被引用消息的文本/标题与指令一起发给 AI
func AI(msg *tgbotapi.Message) bool {
	matches := reAI.FindStringSubmatch(msg.Text)
	if len(matches) < 2 {
		return false
	}
	return runAI(msg, matches[1], false)
}

func AIWS(msg *tgbotapi.Message) bool {
	matches := reAIWS.FindStringSubmatch(msg.Text)
	if len(matches) < 2 {
		return false
	}
	return runAI(msg, matches[1], true)
}

func runAI(msg *tgbotapi.Message, query string, withSearch bool) bool {
	ctx := context.Background()

	userPart := strings.TrimSpace(query)

	if msg.ReplyToMessage != nil {
		quoted := strings.TrimSpace(msg.ReplyToMessage.Text)
		if quoted == "" {
			quoted = strings.TrimSpace(msg.ReplyToMessage.Caption)
		}
		if quoted != "" {
			userPart = quoted + "\n\n---\n\n" + userPart
		}
	}

	var sent *tgbotapi.Message
	if withSearch {
		sent = ReplyText(msg, "联网搜索中…")
		if sent == nil {
			return true
		}
	}

	var sources []searchSource
	var client *genai.Client
	if withSearch {
		if apiKey := Config("ai_api_key"); apiKey != "" {
			if c, err := genai.NewClient(ctx, &genai.ClientConfig{
				APIKey:  apiKey,
				Backend: genai.BackendGeminiAPI,
			}); err == nil {
				client = c
			}
		}
		searchQuery := query
		if client != nil {
			if refined := reformulateQuery(ctx, client, userPart); refined != "" {
				searchQuery = refined
			}
		}
		if ctx, src := tavilySearch(searchQuery); ctx != "" {
			sources = src
			userPart = ctx + "\n" + userPart
		}
		EditText(sent, "思考中…")
	}

	prompt := systemPrompt + userPart
	if prompt == "" {
		return false
	}

	if sent == nil {
		sent = ReplyText(msg, "思考中…")
		if sent == nil {
			return true
		}
	}

	streamAI(sent, prompt, sources, client)
	return true
}

func streamAI(sent *tgbotapi.Message, prompt string, sources []searchSource, client *genai.Client) {
	ctx := context.Background()

	if client == nil {
		apiKey := Config("ai_api_key")
		if apiKey == "" {
			EditText(sent, "AI_API_KEY 未配置")
			return
		}
		var err error
		client, err = genai.NewClient(ctx, &genai.ClientConfig{
			APIKey:  apiKey,
			Backend: genai.BackendGeminiAPI,
		})
		if err != nil {
			EditText(sent, "请求失败："+html.EscapeString(err.Error()))
			return
		}
	}
	model := Config("ai_model")
	if model == "" {
		model = "gemini-3.5-flash"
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

	citationFooter := formatCitations(sources)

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
			if citationFooter != "" {
				mu.Lock()
				final := truncateForTelegram(buf.String())
				mu.Unlock()
				if final != "" {
					EditText(sent, final+citationFooter)
				}
			}
			select {
			case err := <-streamErrCh:
				log.Println("AI stream failed:", err)
				mu.Lock()
				partial := truncateForTelegram(buf.String())
				mu.Unlock()
				if partial == "" {
					EditText(sent, "请求失败："+err.Error())
				} else {
					EditText(sent, partial+"\n\n[请求失败："+err.Error()+"]")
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
