package ai

import (
	"context"
	"html"
	"log"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/go-telegram/bot/models"
	"github.com/sxyazi/bendan/db"
	"github.com/sxyazi/bendan/llm"
)

const (
	// plainPrompt 用于不需要排版的中间结果（搜索关键词、图片分析）。
	plainPrompt = "严格使用无格式的纯文本输出。禁止使用 Markdown、加粗、斜体、标题、列表、代码块、引用、链接、表情符号等任何格式标记，只能输出连续的自然语言文本："

	// markdownPrompt 用于最终回答：允许 Markdown，由 Telegram Rich Messages 渲染。
	markdownPrompt = "使用 Markdown 排版回答，按需使用标题、列表、表格、代码块与引用，禁止使用 HTML 标签与表情符号："

	// effortAuto 让 bot 按模型能力自动决定：支持则 low，不支持则不发送。
	effortAuto = "auto"
	// effortOff 永不发送推理强度。
	effortOff = "off"
)

// effortOptions 是 /aicfg effort 允许的取值。
var effortOptions = []string{effortAuto, effortOff, llm.EffortMinimal, llm.EffortLow, llm.EffortMedium, llm.EffortHigh}

// normalizeEffort 归一化用户输入的 effort，未知取值返回空串。
func normalizeEffort(s string) string {
	v := strings.ToLower(strings.TrimSpace(s))
	for _, o := range effortOptions {
		if v == o {
			return v
		}
	}
	return ""
}

// effortDisplay 把空偏好显示成 auto。
func effortDisplay(pref string) string {
	if pref == "" {
		return effortAuto
	}
	return pref
}

// effortFor 返回最终回答应使用的 effort；空串表示不发送。
//
// 模型不支持推理强度参数时一律不发送，避免给普通模型传参导致 400。
func effortFor(entry *aiEntry, pref string) string {
	if entry == nil || entry.provider == nil || !entry.provider.SupportsEffort(entry.model) {
		return ""
	}
	switch pref {
	case effortOff:
		return ""
	case "", effortAuto:
		return llm.EffortLow
	default:
		return pref
	}
}

// answerSystemPrompt 返回最终回答使用的 system prompt。
//
// 关闭富文本时退回纯文本提示词，避免 Markdown 标记被原样显示。
func answerSystemPrompt() string {
	if richMessagesEnabled() {
		return markdownPrompt
	}
	return plainPrompt
}

var reAI = regexp.MustCompile(`(?mi)^/ai(ws)?(?:@\w+)?(?:\s+([\s\S]+)|$)`)
var reAICfg = regexp.MustCompile(`(?mi)^/aicfg(?:@\w+)?(?:\s+(\S+)(?:\s+(\S+))?)?\s*$`)

func aiUserID(msg *models.Message) int64 {
	if msg == nil || msg.From == nil {
		return 0
	}
	return msg.From.ID
}

// Handle 触发方式：
//
//	/ai <问题>            直接向 AI 提问（支持带图片或引用图片）
//	/aiws <问题>          联网搜索后回答（支持带图片或引用图片）
//	引用消息 + /ai <指令>  把被引用消息的文本/图片与指令一起发给 AI
func Handle(ctx context.Context, bot Bot, msg *models.Message) bool {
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

	return runAI(ctx, bot, msg, query, m[1] == "ws")
}

func runAI(ctx context.Context, bot Bot, msg *models.Message, query string, withSearch bool) bool {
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

	prog := newAIProgress(ctx, bot, msg, pending)
	if prog == nil {
		return true
	}

	stopTyping := startTyping(ctx, bot, msg)
	defer stopTyping()

	entry, effortPref := loadAIRegistry().resolve(aiUserID(msg))
	if err := entry.check(); err != nil {
		prog.Fail(err.Error())
		return true
	}

	var imgData []byte
	var mimeType string
	if hasImg {
		fileID, m := extractImage(msg)
		if fileID != "" {
			data, detectedMime, err := downloadImage(bot, fileID)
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
		prog.Status("联网搜索中…")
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
		prog.Status("思考中…")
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

	streamAI(ctx, prog, entry, llm.Request{
		Model:     entry.model,
		System:    answerSystemPrompt(),
		Prompt:    query,
		Image:     passImg,
		ImageMIME: passMime,
		Effort:    effortFor(entry, effortPref),
	}, sources)
	return true
}

func streamAI(ctx context.Context, prog aiProgress, entry *aiEntry, req llm.Request, sources []searchSource) {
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

	flush := func() {
		mu.Lock()
		text := buf.String()
		mu.Unlock()
		prog.Update(text)
	}

	for {
		select {
		case err := <-streamCh:
			flush()

			mu.Lock()
			final := buf.String()
			mu.Unlock()

			if err != nil {
				log.Println("AI stream failed:", err)
				if final == "" {
					prog.Finish("请求失败："+err.Error(), "", nil)
				} else {
					prog.Finish(final, "\n\n[请求失败："+err.Error()+"]", sources)
				}
				return
			}

			prog.Finish(final, "", sources)
			return
		case <-ctx.Done():
			// 超出时间预算（如 serverless 即将回收实例）：把已生成的内容发出去并标注截断，
			// 避免消息永远停在“思考中…”。
			flush()

			mu.Lock()
			final := buf.String()
			mu.Unlock()

			if final == "" {
				prog.Finish("请求超时，未能完成生成", "", nil)
			} else {
				prog.Finish(final, "\n\n[已超时截断]", sources)
			}
			return
		case <-ticker.C:
			flush()
		}
	}
}

// HandleCfg 触发方式：
//
//	/aicfg                    查看当前使用的 provider、effort 与可用列表
//	/aicfg <provider>         切换当前用户使用的 provider（保存在 MongoDB）
//	/aicfg effort             查看当前 effort 与可选值
//	/aicfg effort <值>        设置当前用户的 effort（保存在 MongoDB）
func HandleCfg(bot Bot, msg *models.Message) bool {
	m := reAICfg.FindStringSubmatch(msg.Text)
	if len(m) < 3 {
		return false
	}

	reg := loadAIRegistry()
	userID := aiUserID(msg)
	entry, effortPref := reg.resolve(userID)

	arg := strings.ToLower(strings.TrimSpace(m[1]))
	value := strings.ToLower(strings.TrimSpace(m[2]))

	switch {
	case arg == "":
		replyText(bot, msg, aiProvidersText(reg, entry.name, effortPref))
		return true

	case arg == "effort":
		if value == "" {
			replyText(bot, msg, aiEffortText(entry, effortPref))
			return true
		}
		if normalizeEffort(value) == "" {
			replyText(bot, msg, "未知的 effort：<code>"+html.EscapeString(value)+"</code>\n\n"+aiEffortText(entry, effortPref))
			return true
		}
		if userID == 0 {
			replyText(bot, msg, "无法识别用户身份，未保存")
			return true
		}
		if err := db.SetAIUserEffort(userID, value); err != nil {
			replyText(bot, msg, "保存失败（需要配置 db_uri）："+html.EscapeString(err.Error()))
			return true
		}

		replyText(bot, msg, "已设置 effort：<code>"+html.EscapeString(value)+"</code>")
		return true

	case value != "":
		replyText(bot, msg, "用法：<code>/aicfg &lt;provider&gt;</code> 或 <code>/aicfg effort &lt;"+strings.Join(effortOptions, "|")+"&gt;</code>")
		return true
	}

	target, ok := reg.get(arg)
	if !ok {
		replyText(bot, msg, "未知的 provider：<code>"+html.EscapeString(arg)+"</code>\n\n"+aiProvidersText(reg, entry.name, effortPref))
		return true
	}
	if userID == 0 {
		replyText(bot, msg, "无法识别用户身份，未保存")
		return true
	}
	if err := db.SetAIUserProvider(userID, target.name); err != nil {
		replyText(bot, msg, "保存失败（需要配置 db_uri）："+html.EscapeString(err.Error()))
		return true
	}

	replyText(bot, msg, "已切换到 <code>"+html.EscapeString(target.name)+"</code>")
	return true
}

func aiProvidersText(reg *aiRegistry, current, effort string) string {
	var sb strings.Builder
	sb.WriteString("当前 provider：<code>" + html.EscapeString(current) + "</code>\n")
	sb.WriteString("当前 effort：<code>" + html.EscapeString(effortDisplay(effort)) + "</code>\n")
	sb.WriteString("可用 provider：\n")

	for i, name := range reg.names() {
		entry, _ := reg.get(name)
		line := "• <code>" + html.EscapeString(name) + "</code>"
		if i == 0 {
			line += "（默认）"
		}
		if err := entry.check(); err != nil {
			line += " — " + html.EscapeString(err.Error())
		}
		if name == current {
			line += " ✓"
		}
		sb.WriteString(line + "\n")
	}

	sb.WriteString("\n用法：<code>/aicfg &lt;provider&gt;</code> 切换 provider；<code>/aicfg effort &lt;" + strings.Join(effortOptions, "|") + "&gt;</code> 设置推理强度")
	return sb.String()
}

func aiEffortText(entry *aiEntry, effort string) string {
	current := effortDisplay(effort)

	var sb strings.Builder
	sb.WriteString("当前 effort：<code>" + html.EscapeString(current) + "</code>\n")
	sb.WriteString("可选值：\n")
	for _, o := range effortOptions {
		line := "• <code>" + o + "</code>"
		if o == current {
			line += " ✓"
		}
		sb.WriteString(line + "\n")
	}

	if entry != nil && entry.provider != nil && !entry.provider.SupportsEffort(entry.model) {
		sb.WriteString("\n注意：当前模型 <code>" + html.EscapeString(entry.model) + "</code> 不支持推理强度参数，设置后不会生效。\n")
	}

	sb.WriteString("\n用法：<code>/aicfg effort &lt;" + strings.Join(effortOptions, "|") + "&gt;</code>")
	return sb.String()
}
