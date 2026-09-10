package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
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
	systemPrompt     = "严格使用无格式的纯文本输出。禁止使用 Markdown、加粗、斜体、标题、列表、代码块、引用、链接、表情符号等任何格式标记，只能输出连续的自然语言文本："
	tavilyEndpoint   = "https://api.tavily.com/search"
	maxTelegramRunes = 3800

	visionModel = "gemma-4-31b-it"
)

func systemInstruction() *genai.Content {
	return genai.NewContentFromParts([]*genai.Part{genai.NewPartFromText(systemPrompt)}, "")
}

var reAI = regexp.MustCompile(`(?mi)^/ai(ws)?(?:@\w+)?(?:\s+([\s\S]+)|$)`)

func isMultimodalModel(model string) bool {
	return strings.HasPrefix(strings.ToLower(model), "gemini-")
}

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

func reformulateQuery(ctx context.Context, client *genai.Client, model, query string) string {
	prompt := "为用户提问生成最适合联网搜索的关键词（仅返回关键词本身，不要标点、不要任何解释或前后缀）：\n\n" + query
	temp := float32(0.1)
	resp, err := client.Models.GenerateContent(ctx,
		model,
		genai.Text(prompt),
		&genai.GenerateContentConfig{
			SystemInstruction: systemInstruction(),
			MaxOutputTokens:   40,
			Temperature:       &temp,
		},
	)
	if err != nil || resp == nil {
		return ""
	}
	s := strings.TrimSpace(resp.Text())
	if len(s) >= 2 {
		first, last := s[0], s[len(s)-1]
		if (first == '"' && last == '"') || (first == '`' && last == '`') {
			s = s[1 : len(s)-1]
		}
	}
	return strings.TrimSpace(strings.TrimRight(s, ".,"))
}

func extractImage(msg *tgbotapi.Message) (fileID string, mimeType string) {
	if len(msg.Photo) > 0 {
		return msg.Photo[len(msg.Photo)-1].FileID, "image/jpeg"
	}
	if msg.Document != nil && strings.HasPrefix(msg.Document.MimeType, "image/") {
		return msg.Document.FileID, msg.Document.MimeType
	}
	if msg.ReplyToMessage != nil {
		if len(msg.ReplyToMessage.Photo) > 0 {
			return msg.ReplyToMessage.Photo[len(msg.ReplyToMessage.Photo)-1].FileID, "image/jpeg"
		}
		if msg.ReplyToMessage.Document != nil && strings.HasPrefix(msg.ReplyToMessage.Document.MimeType, "image/") {
			return msg.ReplyToMessage.Document.FileID, msg.ReplyToMessage.Document.MimeType
		}
	}
	return "", ""
}

func hasImage(msg *tgbotapi.Message) bool {
	id, _ := extractImage(msg)
	return id != ""
}

func downloadImage(fileID string) ([]byte, string, error) {
	if Bot == nil {
		return nil, "", errors.New("bot is not initialized")
	}
	fileURL, err := Bot.GetFileDirectURL(fileID)
	if err != nil {
		return nil, "", err
	}
	rc, err := DownloadFile(fileURL)
	if err != nil {
		return nil, "", err
	}
	defer rc.Close()

	data, err := io.ReadAll(rc)
	if err != nil {
		return nil, "", err
	}

	mimeType := http.DetectContentType(data)
	if !strings.HasPrefix(mimeType, "image/") {
		mimeType = "image/jpeg"
	}
	return data, mimeType, nil
}

func analyzeImage(ctx context.Context, client *genai.Client, imgData []byte, mimeType string, userQuery string) (string, error) {
	model := Config("ai_vision_model")
	if model == "" {
		model = visionModel
	}

	var prompt string
	if userQuery != "" {
		prompt = fmt.Sprintf("请详细观察并分析这张图片的内容。结合用户的问题提取并描述所有相关的细节、文字、视觉特征与场景背景：\n用户提问：%s\n\n请输出客观、详尽、准确的图片分析结果：", userQuery)
	} else {
		prompt = "请详细观察并分析这张图片的内容，包括画面主体、场景环境、可见文字与细节特征，输出客观、详尽、准确的图片分析结果："
	}

	contents := []*genai.Content{
		genai.NewContentFromParts([]*genai.Part{
			genai.NewPartFromBytes(imgData, mimeType),
			genai.NewPartFromText(prompt),
		}, ""),
	}

	config := &genai.GenerateContentConfig{
		SystemInstruction: systemInstruction(),
	}
	resp, err := client.Models.GenerateContent(ctx, model, contents, config)
	if err != nil {
		return "", err
	}
	if resp == nil {
		return "", errors.New("empty response from vision model")
	}
	return strings.TrimSpace(resp.Text()), nil
}

// AI 触发方式：
//
//	/ai <问题>            直接向 AI 提问（支持带图片或引用图片）
//	/aiws <问题>          联网搜索后回答（支持带图片或引用图片）
//	引用消息 + /ai <指令>  把被引用消息的文本/图片与指令一起发给 AI
func AI(msg *tgbotapi.Message) bool {
	text := msg.Text
	if text == "" {
		text = msg.Caption
	}
	m := reAI.FindStringSubmatch(text)
	if len(m) < 3 {
		return false
	}

	query := strings.TrimSpace(m[2])
	if query == "" && !hasImage(msg) {
		if msg.ReplyToMessage == nil || (strings.TrimSpace(msg.ReplyToMessage.Text) == "" && strings.TrimSpace(msg.ReplyToMessage.Caption) == "") {
			return false
		}
	}

	return runAI(msg, query, m[1] == "ws")
}

func runAI(msg *tgbotapi.Message, query string, withSearch bool) bool {
	ctx := context.Background()

	query = strings.TrimSpace(query)
	hasImg := hasImage(msg)
	if query == "" {
		if hasImg {
			if withSearch {
				query = "这是什么？请联网搜索详细信息并介绍。"
			} else {
				query = "请详细分析并描述这张图片。"
			}
		} else if msg.ReplyToMessage != nil {
			query = "请解释或总结上述引用内容。"
		}
	}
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
	if hasImg {
		pending = "分析图片中…"
	} else if withSearch {
		pending = "联网搜索中…"
	}

	sent := ReplyText(msg, pending)
	if sent == nil {
		return true
	}

	var client *genai.Client
	if hasImg || withSearch {
		apiKey := Config("ai_api_key")
		if apiKey == "" {
			EditText(sent, "AI_API_KEY 未配置")
			return true
		}
		c, err := genai.NewClient(ctx, &genai.ClientConfig{
			APIKey:  apiKey,
			Backend: genai.BackendGeminiAPI,
		})
		if err != nil {
			EditText(sent, "请求失败："+html.EscapeString(err.Error()))
			return true
		}
		client = c
	}

	var imgData []byte
	var mimeType string
	if hasImg && client != nil {
		fileID, m := extractImage(msg)
		if fileID != "" {
			data, detectedMime, err := downloadImage(fileID)
			if err != nil {
				log.Println("Failed to download image:", err)
			} else {
				imgData = data
				mimeType = m
				if detectedMime != "" {
					mimeType = detectedMime
				}
			}
		}
	}

	mainModel := Config("ai_model")
	if mainModel == "" {
		mainModel = "gemini-3.5-flash"
	}
	inlineVision := isMultimodalModel(mainModel)

	var imageAnalysis string
	if hasImg && !inlineVision && client != nil && len(imgData) > 0 {
		analysis, err := analyzeImage(ctx, client, imgData, mimeType, userQuery)
		if err != nil {
			log.Println("Image analysis failed:", err)
		} else if analysis != "" {
			imageAnalysis = analysis
		}
	}

	var sources []searchSource
	if withSearch {
		EditText(sent, "联网搜索中…")
		searchInput := userQuery
		if quoted != "" {
			searchInput = searchInput + "\n\n引用消息：\n" + quoted
		}
		if client != nil {
			if refined := reformulateQuery(ctx, client, mainModel, searchInput); refined != "" {
				searchInput = refined
			}
		}
		if snippet, src := tavilySearch(searchInput); snippet != "" {
			sources = src
			query = snippet + "\n" + query
		}
	}

	if imageAnalysis != "" {
		query = "图片分析结果：\n" + imageAnalysis + "\n\n" + query
	}

	if hasImg || withSearch {
		EditText(sent, "思考中…")
	}

	if query == "" {
		return false
	}

	var passImg []byte
	var passMime string
	if hasImg && inlineVision && len(imgData) > 0 {
		passImg = imgData
		passMime = mimeType
	}

	streamAI(sent, query, sources, client, passImg, passMime)
	return true
}

func truncateForStream(s string) string {
	if utf8.RuneCountInString(s) <= maxTelegramRunes {
		return s
	}
	return TruncateUTF8(s, maxTelegramRunes) + "…"
}

func streamAI(sent *tgbotapi.Message, prompt string, sources []searchSource, client *genai.Client, imgData []byte, mimeType string) {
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

	var contents []*genai.Content
	if len(imgData) > 0 {
		contents = []*genai.Content{
			genai.NewContentFromParts([]*genai.Part{
				genai.NewPartFromBytes(imgData, mimeType),
				genai.NewPartFromText(prompt),
			}, ""),
		}
	} else {
		contents = genai.Text(prompt)
	}

	var (
		mu       sync.Mutex
		buf      strings.Builder
		streamCh = make(chan error, 1)
	)

	config := &genai.GenerateContentConfig{
		SystemInstruction: systemInstruction(),
	}
	go func() {
		defer close(streamCh)
		for result, err := range client.Models.GenerateContentStream(ctx, model, contents, config) {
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
