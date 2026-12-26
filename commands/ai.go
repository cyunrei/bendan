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

	tgb "github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/sxyazi/bendan/ai"
	"github.com/sxyazi/bendan/db"
	. "github.com/sxyazi/bendan/utils"
)

const (
	systemPrompt     = "严格使用无格式的纯文本输出。禁止使用 Markdown、加粗、斜体、标题、列表、代码块、引用、链接、表情符号等任何格式标记，只能输出连续的自然语言文本："
	tavilyEndpoint   = "https://api.tavily.com/search"
	maxTelegramRunes = 3800
)

var reAI = regexp.MustCompile(`(?mi)^/ai(ws)?(?:@\w+)?(?:\s+([\s\S]+)|$)`)

type searchSource struct {
	Title string
	URL   string
}

// aiEntry 表示一个已配置的 provider。
type aiEntry struct {
	name        string
	provider    ai.Provider // nil 表示未配置
	err         error       // 未配置原因
	model       string
	visionModel string
}

// aiRegistry 保存所有已配置的 provider，order 的第一个为默认。
type aiRegistry struct {
	order   []string
	entries map[string]*aiEntry
}

var (
	aiRegistryOnce sync.Once
	aiRegistryInst *aiRegistry
)

// aiProviders 返回已配置的 provider 名称列表，第一个为默认。
func aiProviders() []string {
	raw := Config("ai_providers")
	if strings.TrimSpace(raw) == "" {
		raw = Config("ai_provider")
	}
	if strings.TrimSpace(raw) == "" {
		raw = ai.ProviderGoogle
	}

	var names []string
	seen := make(map[string]struct{})
	for _, field := range strings.FieldsFunc(raw, func(r rune) bool {
		// 兼容逗号、分号、空白分隔，以及 .config 中写成 JSON 数组的形式。
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' || r == '\r' ||
			r == '[' || r == ']' || r == '"'
	}) {
		name := ai.Normalize(field)
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}

	if len(names) == 0 {
		names = []string{ai.ProviderGoogle}
	}
	return names
}

// aiConfig 读取 provider 级别的配置：ai_<name>_<key>。
// 旧的 ai_<key>（ai_api_key / ai_model / ai_vision_model）只对 google 生效，
// 避免把 Google 的 key 误当成其他 provider 的。
func aiConfig(name, key string) string {
	if v := Config("ai_" + name + "_" + key); v != "" {
		return v
	}
	if ai.IsGoogle(name) {
		return Config("ai_" + key)
	}
	return ""
}

func loadAIRegistry() *aiRegistry {
	aiRegistryOnce.Do(func() {
		reg := &aiRegistry{entries: make(map[string]*aiEntry)}

		for _, name := range aiProviders() {
			entry := &aiEntry{name: name}

			entry.model = aiConfig(name, "model")
			if entry.model == "" {
				entry.model = ai.DefaultModel(name)
			}
			entry.visionModel = aiConfig(name, "vision_model")
			if entry.visionModel == "" {
				entry.visionModel = ai.DefaultVisionModel(name)
			}

			apiKey := aiConfig(name, "api_key")
			if apiKey == "" {
				entry.err = fmt.Errorf("AI_%s_API_KEY 未配置", strings.ToUpper(name))
			} else if p, err := ai.New(ai.Options{
				Name:    name,
				APIKey:  apiKey,
				BaseURL: aiConfig(name, "base_url"),
			}); err != nil {
				entry.err = err
				log.Println("AI provider", name, "initialization failed:", err)
			} else {
				entry.provider = p
			}

			reg.order = append(reg.order, name)
			reg.entries[name] = entry
		}

		aiRegistryInst = reg
	})

	return aiRegistryInst
}

func (r *aiRegistry) names() []string {
	return append([]string(nil), r.order...)
}

func (r *aiRegistry) get(name string) (*aiEntry, bool) {
	entry, ok := r.entries[ai.Normalize(name)]
	return entry, ok
}

// resolve 返回该用户应使用的 provider：优先用户偏好（MongoDB），否则默认（列表第一个）。
func (r *aiRegistry) resolve(userID int64) *aiEntry {
	if userID != 0 {
		if u, err := db.GetAIUser(userID); err != nil {
			log.Println("Failed to read AI user preference:", err)
		} else if u != nil && strings.TrimSpace(u.Provider) != "" {
			if entry, ok := r.get(u.Provider); ok {
				return entry
			}
			log.Printf("AI provider %q of user %d is not configured, falling back to default", u.Provider, userID)
		}
	}

	if len(r.order) == 0 {
		return &aiEntry{name: ai.ProviderGoogle, err: errors.New("AI_PROVIDERS 未配置")}
	}
	return r.entries[r.order[0]]
}

// check 返回该 provider 不可用时的原因，可用时返回 nil。
func (e *aiEntry) check() error {
	if e.provider == nil {
		if e.err != nil {
			return e.err
		}
		return fmt.Errorf("provider %s 未配置", e.name)
	}
	if e.model == "" {
		return fmt.Errorf("AI_%s_MODEL 未配置", strings.ToUpper(e.name))
	}
	return nil
}

func aiUserID(msg *models.Message) int64 {
	if msg == nil || msg.From == nil {
		return 0
	}
	return msg.From.ID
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

func reformulateQuery(ctx context.Context, entry *aiEntry, query string) string {
	prompt := "为用户提问生成最适合联网搜索的关键词（仅返回关键词本身，不要标点、不要任何解释或前后缀）：\n\n" + query
	temp := 0.1
	text, err := entry.provider.Generate(ctx, ai.Request{
		Model:       entry.model,
		System:      systemPrompt,
		Prompt:      prompt,
		MaxTokens:   40,
		Temperature: &temp,
	})
	if err != nil {
		log.Println("Query reformulation failed:", err)
		return ""
	}

	s := strings.TrimSpace(text)
	if len(s) >= 2 {
		first, last := s[0], s[len(s)-1]
		if (first == '"' && last == '"') || (first == '`' && last == '`') {
			s = s[1 : len(s)-1]
		}
	}
	return strings.TrimSpace(strings.TrimRight(s, ".,"))
}

func extractImage(msg *models.Message) (fileID string, mimeType string) {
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

func hasImage(msg *models.Message) bool {
	id, _ := extractImage(msg)
	return id != ""
}

func downloadImage(fileID string) ([]byte, string, error) {
	if Bot == nil {
		return nil, "", errors.New("bot is not initialized")
	}
	file, err := Bot.GetFile(context.Background(), &tgb.GetFileParams{FileID: fileID})
	if err != nil {
		return nil, "", err
	}
	rc, err := DownloadFile(Bot.FileDownloadLink(file))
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

func analyzeImage(ctx context.Context, entry *aiEntry, imgData []byte, mimeType string, userQuery string) (string, error) {
	var prompt string
	if userQuery != "" {
		prompt = fmt.Sprintf("请详细观察并分析这张图片的内容。结合用户的问题提取并描述所有相关的细节、文字、视觉特征与场景背景：\n用户提问：%s\n\n请输出客观、详尽、准确的图片分析结果：", userQuery)
	} else {
		prompt = "请详细观察并分析这张图片的内容，包括画面主体、场景环境、可见文字与细节特征，输出客观、详尽、准确的图片分析结果："
	}

	text, err := entry.provider.Generate(ctx, ai.Request{
		Model:     entry.visionModel,
		System:    systemPrompt,
		Prompt:    prompt,
		Image:     imgData,
		ImageMIME: mimeType,
	})
	if err != nil {
		return "", err
	}
	if text == "" {
		return "", errors.New("empty response from vision model")
	}
	return text, nil
}

// AI 触发方式：
//
//	/ai <问题>            直接向 AI 提问（支持带图片或引用图片）
//	/aiws <问题>          联网搜索后回答（支持带图片或引用图片）
//	引用消息 + /ai <指令>  把被引用消息的文本/图片与指令一起发给 AI
func AI(ctx context.Context, msg *models.Message) bool {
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

	return runAI(ctx, msg, query, m[1] == "ws")
}

func runAI(ctx context.Context, msg *models.Message, query string, withSearch bool) bool {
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

	entry := loadAIRegistry().resolve(aiUserID(msg))
	if err := entry.check(); err != nil {
		EditText(sent, html.EscapeString(err.Error()))
		return true
	}

	var imgData []byte
	var mimeType string
	if hasImg {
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

	inlineVision := entry.provider.SupportsImage(entry.model)
	if hasImg && !inlineVision && entry.visionModel == "" {
		// 没有独立的 vision 模型时，直接把图片交给主模型（best-effort）。
		inlineVision = true
	}

	var imageAnalysis string
	if hasImg && !inlineVision && len(imgData) > 0 {
		analysis, err := analyzeImage(ctx, entry, imgData, mimeType, userQuery)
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
		if refined := reformulateQuery(ctx, entry, searchInput); refined != "" {
			searchInput = refined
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

	streamAI(ctx, sent, entry, ai.Request{
		Model:     entry.model,
		System:    systemPrompt,
		Prompt:    query,
		Image:     passImg,
		ImageMIME: passMime,
	}, sources)
	return true
}

func truncateForStream(s string) string {
	if utf8.RuneCountInString(s) <= maxTelegramRunes {
		return s
	}
	return TruncateUTF8(s, maxTelegramRunes) + "…"
}

func streamAI(ctx context.Context, sent *models.Message, entry *aiEntry, req ai.Request, sources []searchSource) {
	var (
		mu       sync.Mutex
		buf      strings.Builder
		streamCh = make(chan error, 1)
	)

	go func() {
		defer close(streamCh)
		streamCh <- entry.provider.Stream(ctx, req, func(delta string) {
			mu.Lock()
			buf.WriteString(delta)
			mu.Unlock()
		})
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
			escaped := html.EscapeString(final)
			if citationFooter != "" && final != "" {
				EditText(sent, escaped+citationFooter)
			}
			if err != nil {
				log.Println("AI stream failed:", err)
				if final == "" {
					EditText(sent, "请求失败："+html.EscapeString(err.Error()))
				} else {
					EditText(sent, escaped+"\n\n[请求失败："+html.EscapeString(err.Error())+"]")
				}
			}
			return
		case <-ctx.Done():
			// 超出时间预算（如 serverless 即将回收实例）：把已生成的内容发出去并标注截断，
			// 避免消息永远停在“思考中…”。
			flush()
			mu.Lock()
			final := truncateForStream(buf.String())
			mu.Unlock()
			if final == "" {
				EditText(sent, "请求超时，未能完成生成")
			} else {
				EditText(sent, html.EscapeString(final)+citationFooter+"\n\n[已超时截断]")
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
