package commands

import (
	"bytes"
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
	"unicode/utf8"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	. "github.com/sxyazi/bendan/utils"
	"google.golang.org/genai"
)

const (
	systemPrompt     = "输出无格式的纯文本："
	tavilyEndpoint   = "https://api.tavily.com/search"
	maxTelegramRunes = 3800

	reformulationModel = "gemma-4-31b-it"
)

var reAI = regexp.MustCompile(`(?mi)^/ai(ws)?\b\s+([\s\S]+)`)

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
	req, err := http.NewRequest(http.MethodPost, tavilyEndpoint, bytes.NewReader(body))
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

func reformulateQuery(ctx context.Context, client *genai.Client, query string) string {
	prompt := "为用户提问生成最适合联网搜索的关键词（仅返回关键词本身，不要标点、不要任何解释或前后缀）：\n\n" + query
	temp := float32(0.1)
	resp, err := client.Models.GenerateContent(ctx,
		reformulationModel,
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
//	/aiws <问题>          联网搜索后回答
//	引用消息 + /ai <指令>  把被引用消息的文本/标题与指令一起发给 AI
func AI(msg *tgbotapi.Message) bool {
	m := reAI.FindStringSubmatch(msg.Text)
	if len(m) < 3 {
		return false
	}
	return runAI(msg, m[2], m[1] == "ws")
}

func runAI(msg *tgbotapi.Message, query string, withSearch bool) bool {
	ctx := context.Background()

	query = strings.TrimSpace(query)
	userQuery := query

	var quoted string
	if msg.ReplyToMessage != nil {
		quoted = strings.TrimSpace(msg.ReplyToMessage.Text)
		if quoted == "" {
			quoted = strings.TrimSpace(msg.ReplyToMessage.Caption)
		}
		if quoted != "" {
			query = "引用信息：\n" + quoted + "\n对话提问：\n" + userQuery
		}
	}

	pending := "思考中…"
	if withSearch {
		pending = "联网搜索中…"
	}

	sent := ReplyText(msg, pending)
	if sent == nil {
		return true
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
		searchInput := userQuery
		if quoted != "" {
			searchInput = userQuery + "\n\n引用消息：\n" + quoted
		}
		searchQuery := searchInput
		if client != nil {
			if refined := reformulateQuery(ctx, client, searchInput); refined != "" {
				searchQuery = refined
			}
		}
		if snippet, src := tavilySearch(searchQuery); snippet != "" {
			sources = src
			query = snippet + "\n" + query
		}
		EditText(sent, "思考中…")
	}

	prompt := systemPrompt + query
	if prompt == "" {
		return false
	}

	streamAI(sent, prompt, sources, client)
	return true
}

func truncateForStream(s string) string {
	if utf8.RuneCountInString(s) <= maxTelegramRunes {
		return s
	}
	return TruncateUTF8(s, maxTelegramRunes) + "…"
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
		mu       sync.Mutex
		buf      strings.Builder
		streamCh = make(chan error, 1)
	)

	go func() {
		defer close(streamCh)
		for result, err := range client.Models.GenerateContentStream(ctx, model, genai.Text(prompt), nil) {
			if err != nil {
				streamCh <- err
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
		text := buf.String()
		mu.Unlock()
		text = truncateForStream(text)
		if text == "" || text == lastSent {
			return
		}
		if EditText(sent, html.EscapeString(text)) {
			lastSent = text
		}
	}

	for {
		select {
		case err := <-streamCh:
			flush()
			mu.Lock()
			final := buf.String()
			mu.Unlock()
			final = truncateForStream(final)
			if citationFooter != "" && final != "" {
				EditText(sent, final+citationFooter)
			}
			if err != nil {
				log.Println("AI stream failed:", err)
				if final == "" {
					EditText(sent, "请求失败："+err.Error())
				} else {
					EditText(sent, final+"\n\n[请求失败："+err.Error()+"]")
				}
			}
			return
		case <-ticker.C:
			flush()
		}
	}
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
	s := strings.TrimSpace(raw)
	if len(s) >= 2 {
		first, last := s[0], s[len(s)-1]
		if (first == '"' && last == '"') || (first == '`' && last == '`') {
			s = s[1 : len(s)-1]
		}
	}
	return strings.TrimSpace(strings.TrimRight(s, ".,"))
}
