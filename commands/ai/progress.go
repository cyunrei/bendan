package ai

import (
	"context"
	"html"
	"log"
	"strings"
	"sync"
	"time"

	tgb "github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

const (
	// typingInterval 是补发“正在输入”的间隔，动作本身约 5 秒后失效。
	typingInterval = 4 * time.Second
	// maxRichEditFails 是富文本编辑连续失败多少次后降级为纯文本。
	maxRichEditFails = 3
	// sendTimeout 是单次 Bot API 调用的超时。
	sendTimeout = 15 * time.Second
)

// aiProgress 负责把 AI 的生成过程呈现给用户。
type aiProgress interface {
	// Status 更新中间状态（如“联网搜索中…”）。
	Status(text string)
	// Update 用当前已生成的内容刷新展示（流式）。
	Update(text string)
	// Finish 发送最终内容；suffix 为附加说明（请求失败、超时截断），sources 为引用来源。
	Finish(text, suffix string, sources []searchSource)
	// Fail 在开始生成前报告错误（如 provider 未配置）。
	Fail(text string)
}

// startTyping 在群组与频道里持续发送“正在输入”动作，返回停止函数（可重复调用）。
//
// 私聊已有草稿预览，不需要再叠加输入指示。
func startTyping(ctx context.Context, bot Bot, msg *models.Message) func() {
	if msg.Chat.Type == models.ChatTypePrivate {
		return func() {}
	}

	send := func() {
		if _, err := bot.SendChatAction(ctx, &tgb.SendChatActionParams{
			ChatID:          msg.Chat.ID,
			MessageThreadID: msg.MessageThreadID,
			Action:          models.ChatActionTyping,
		}); err != nil {
			log.Println("Failed to send chat action:", err)
		}
	}

	send()

	done := make(chan struct{})
	var once sync.Once
	go func() {
		ticker := time.NewTicker(typingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				send()
			}
		}
	}()

	return func() { once.Do(func() { close(done) }) }
}

// sendCtx 返回一个脱离取消链、但带固定超时的 context。
//
// serverless 超出时间预算时 ctx 会被取消，但已经生成的内容必须还能发出去；
// 同时给一个固定超时，避免 Telegram 挂住时把整个函数拖到被平台强杀。
func sendCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithTimeout(context.WithoutCancel(ctx), sendTimeout)
}

// newAIProgress 按会话类型选择展示方式，占位消息发送失败时返回 nil。
func newAIProgress(ctx context.Context, bot Bot, msg *models.Message, pending string) aiProgress {
	rich := richMessagesEnabled()

	// 私聊支持草稿：边生成边预览，不需要占位消息。
	if rich && msg.Chat.Type == models.ChatTypePrivate {
		return &draftProgress{ctx: ctx, bot: bot, msg: msg, draftID: msg.ID}
	}

	// 群组与频道没有草稿，但 editMessageText 支持 rich_message，可以靠反复编辑流式渲染。
	if rich {
		p, err := newPlaceholder(ctx, bot, msg, pending, true)
		switch {
		case err == nil:
			return p
		case richUnavailable(err):
			log.Println("Rich message is unavailable, falling back to plain text:", err)
		default:
			// 限流、权限与网络错误不该静默改变渲染方式：只把占位降级为纯文本，
			// wantRich 保持为 true，结束时仍会再试一次富文本。
			log.Println("Failed to send rich placeholder:", err)
			p, plainErr := newPlaceholder(ctx, bot, msg, pending, false)
			if plainErr != nil {
				log.Println("Failed to send placeholder:", plainErr)
				return nil
			}
			p.wantRich = true
			return p
		}
	}

	// 富文本不可用或已关闭：占位消息 + 纯文本流式编辑。
	p, err := newPlaceholder(ctx, bot, msg, pending, false)
	if err != nil {
		log.Println("Failed to send placeholder:", err)
		return nil
	}
	return p
}

// draftProgress 用 sendRichMessageDraft 边生成边预览，结束时用 sendRichMessage 落库。
//
// 草稿只是 30 秒的临时预览，最终内容必须再发一次才会留在聊天里。
type draftProgress struct {
	ctx      context.Context
	bot      Bot
	msg      *models.Message
	draftID  int
	lastSent string

	// degraded 在草稿不可用时接管：占位消息 + 纯文本流式编辑。
	degraded *messageProgress
	// plain 表示连占位消息都发不出去，中间过程不再展示。
	plain bool
}

func (p *draftProgress) Status(text string) { p.emit(text) }
func (p *draftProgress) Update(text string) { p.emit(text) }

// emit 刷新一次草稿；草稿不可用时降级为占位消息 + 纯文本流式编辑。
func (p *draftProgress) emit(text string) {
	if p.degraded != nil {
		p.degraded.emit(text)
		return
	}
	if p.plain {
		return
	}
	if p.sendDraft(text) {
		return
	}

	p.degrade()
	if p.degraded != nil {
		p.degraded.emit(text)
	}
}

func (p *draftProgress) Finish(text, suffix string, sources []searchSource) {
	if p.degraded != nil {
		p.degraded.Finish(text, suffix, sources)
		return
	}

	c, cancel := sendCtx(p.ctx)
	defer cancel()

	// ctx 可能已经超时（serverless 即将回收实例），最终内容不能再跟着它取消。
	_, err := p.bot.SendRichMessage(c, &tgb.SendRichMessageParams{
		ChatID:          p.msg.Chat.ID,
		MessageThreadID: p.msg.MessageThreadID,
		RichMessage:     models.InputRichMessage{Markdown: richContent(text, suffix, sources)},
		ReplyParameters: &models.ReplyParameters{MessageID: p.msg.ID, AllowSendingWithoutReply: true},
	})
	if err == nil {
		return
	}
	log.Println("Failed to send rich message:", err)

	// 富文本发不出去时退回纯文本；草稿会自行消失，不会留下重复内容。
	sendPlainChunks(p.ctx, p.bot, p.msg, text, suffix, sources)
}

func (p *draftProgress) Fail(text string) {
	if p.degraded != nil {
		p.degraded.Fail(text)
		return
	}
	_, _ = replyText(p.ctx, p.bot, p.msg, html.EscapeString(text))
}

// sendDraft 刷新一次草稿，返回 false 表示富文本草稿不可用、调用方应当降级。
func (p *draftProgress) sendDraft(text string) bool {
	if text == "" || text == p.lastSent {
		return true
	}

	_, err := p.bot.SendRichMessageDraft(p.ctx, &tgb.SendRichMessageDraftParams{
		ChatID:          p.msg.Chat.ID,
		MessageThreadID: p.msg.MessageThreadID,
		DraftID:         p.draftID,
		RichMessage:     models.InputRichMessage{Markdown: truncateRich(text)},
	})
	if err == nil {
		p.lastSent = text
		return true
	}
	if richUnavailable(err) {
		log.Println("Rich message draft is unavailable:", err)
		return false
	}

	log.Println("Failed to send rich message draft:", err)
	return true
}

func (p *draftProgress) degrade() {
	degraded, err := newPlaceholder(p.ctx, p.bot, p.msg, "思考中…", false)
	if err != nil {
		log.Println("Failed to send placeholder:", err)
		p.plain = true
		return
	}
	p.degraded = degraded
}

// messageProgress 先发一条占位消息，再把状态与内容编辑进去。
//
// rich 为 true 时用 editMessageText(rich_message) 刷新，实时渲染 Markdown；
// 为 false 时退回纯文本流式编辑。wantRich 记住用户是否想要富文本，
// 这样即使中途降级，结束时仍会再试一次富文本。
type messageProgress struct {
	ctx         context.Context
	bot         Bot
	msg         *models.Message
	sent        *models.Message
	rich        bool
	wantRich    bool
	lastContent string
	richFails   int
}

// newPlaceholder 发一条占位消息，rich 为 true 时发富文本占位。
func newPlaceholder(ctx context.Context, bot Bot, msg *models.Message, pending string, rich bool) (*messageProgress, error) {
	var (
		sent *models.Message
		err  error
	)

	if rich {
		c, cancel := sendCtx(ctx)
		sent, err = bot.SendRichMessage(c, &tgb.SendRichMessageParams{
			ChatID:          msg.Chat.ID,
			MessageThreadID: msg.MessageThreadID,
			RichMessage:     models.InputRichMessage{Markdown: pending},
			ReplyParameters: &models.ReplyParameters{MessageID: msg.ID, AllowSendingWithoutReply: true},
		})
		cancel()
	} else {
		sent, err = replyText(ctx, bot, msg, pending)
	}
	if err != nil {
		return nil, err
	}

	return &messageProgress{ctx: ctx, bot: bot, msg: msg, sent: sent, rich: rich, wantRich: rich, lastContent: pending}, nil
}

// edit 把内容以纯文本编辑进占位消息，内容没变时不重复请求（避免 “message is not modified”）。
func (p *messageProgress) edit(content string) {
	if content == p.lastContent {
		return
	}
	if editText(p.ctx, p.bot, p.sent, content) {
		p.lastContent = content
	}
}

// editRich 用富文本刷新占位消息，返回是否成功。
//
// 流式过程中的 Markdown 常常是半截的（未闭合的 ** 或 ```），单帧解析失败时跳过这一帧、
// 保留上一帧好内容；连续失败 maxRichEditFails 次才降级为纯文本编辑。
func (p *messageProgress) editRich(content string) bool {
	if content == p.lastContent {
		return true
	}

	c, cancel := sendCtx(p.ctx)
	defer cancel()

	_, err := p.bot.EditMessageText(c, &tgb.EditMessageTextParams{
		ChatID:      p.sent.Chat.ID,
		MessageID:   p.sent.ID,
		RichMessage: &models.InputRichMessage{Markdown: content},
	})
	if err == nil || notModified(err) {
		p.lastContent = content
		p.richFails = 0
		return true
	}

	if !richUnavailable(err) {
		// 限流、权限与网络错误不该静默改变渲染方式。
		log.Println("Failed to edit rich message:", err)
		return false
	}

	p.richFails++
	log.Println("Rich message edit rejected:", err)
	if p.richFails >= maxRichEditFails {
		log.Println("Rich message edits keep failing, falling back to plain text")
		p.rich = false
	}
	return false
}

// sendRichFinal 补发一条富文本消息并删掉占位消息，返回是否成功。
func (p *messageProgress) sendRichFinal(text, suffix string, sources []searchSource) bool {
	c, cancel := sendCtx(p.ctx)
	defer cancel()

	_, err := p.bot.SendRichMessage(c, &tgb.SendRichMessageParams{
		ChatID:          p.sent.Chat.ID,
		MessageThreadID: p.msg.MessageThreadID,
		RichMessage:     models.InputRichMessage{Markdown: richContent(text, suffix, sources)},
		ReplyParameters: &models.ReplyParameters{MessageID: p.msg.ID, AllowSendingWithoutReply: true},
	})
	if err != nil {
		log.Println("Failed to send rich message:", err)
		return false
	}
	if !deleteMessage(p.ctx, p.bot, p.sent) {
		log.Println("Failed to delete the placeholder, the reply may appear twice")
	}
	return true
}

func (p *messageProgress) Status(text string) { p.emit(text) }
func (p *messageProgress) Update(text string) { p.emit(text) }

// emit 把中间状态或已生成的内容刷新进占位消息。
func (p *messageProgress) emit(text string) {
	if text == "" {
		return
	}
	if p.rich {
		p.editRich(truncateRich(text))
		return
	}
	p.edit(html.EscapeString(truncateForStream(text)))
}

func (p *messageProgress) Finish(text, suffix string, sources []searchSource) {
	if text == "" && suffix == "" && len(sources) == 0 {
		// 没有任何内容时也要收尾，否则占位消息会永远停在“思考中…”。
		text = emptyReply
	}

	if p.wantRich {
		if p.rich && p.editRich(richContent(text, suffix, sources)) {
			return
		}
		// 富文本编辑不可用：补发一条富文本消息并删掉占位消息。
		if p.sendRichFinal(text, suffix, sources) {
			return
		}
	}

	// 纯文本兜底：首段编辑进占位消息，过长时补发后续段。
	chunks := plainChunks(text, suffix, sources)
	if len(chunks) == 0 {
		return
	}
	p.edit(chunks[0])
	for _, chunk := range chunks[1:] {
		_, _ = replyText(p.ctx, p.bot, p.msg, chunk)
	}
}

func (p *messageProgress) Fail(text string) {
	// 错误文本可能带 HTML 特殊字符，统一走纯文本编辑。
	p.edit(html.EscapeString(text))
}

// notModified 判断错误是否只是“内容没有变化”，这类错误不算失败。
func notModified(err error) bool {
	return err != nil && strings.Contains(err.Error(), "message is not modified")
}

// sendPlainChunks 把最终内容按纯文本分段发出，用于没有占位消息可复用的场景。
func sendPlainChunks(ctx context.Context, bot Bot, msg *models.Message, text, suffix string, sources []searchSource) {
	for _, chunk := range plainChunks(text, suffix, sources) {
		_, _ = replyText(ctx, bot, msg, chunk)
	}
}

// replyText 回复一条 HTML 纯文本消息。
func replyText(ctx context.Context, bot Bot, msg *models.Message, text string) (*models.Message, error) {
	c, cancel := sendCtx(ctx)
	defer cancel()

	m, err := bot.SendMessage(c, &tgb.SendMessageParams{
		ChatID:             msg.Chat.ID,
		Text:               text,
		ParseMode:          models.ParseModeHTML,
		LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: tgb.True()},
		ReplyParameters:    &models.ReplyParameters{MessageID: msg.ID},
	})
	if err != nil {
		log.Println("Error occurred while replying text:", err)
		return nil, err
	}
	return m, nil
}

// editText 编辑一条已发送的消息，返回是否成功。
func editText(ctx context.Context, bot Bot, sent *models.Message, text string) bool {
	c, cancel := sendCtx(ctx)
	defer cancel()

	_, err := bot.EditMessageText(c, &tgb.EditMessageTextParams{
		ChatID:             sent.Chat.ID,
		MessageID:          sent.ID,
		Text:               text,
		ParseMode:          models.ParseModeHTML,
		LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: tgb.True()},
	})
	if err != nil {
		log.Println("Error occurred while editing text:", err)
	}
	return err == nil
}

// deleteMessage 删除一条已发送的消息，返回是否成功。
func deleteMessage(ctx context.Context, bot Bot, sent *models.Message) bool {
	c, cancel := sendCtx(ctx)
	defer cancel()

	_, err := bot.DeleteMessage(c, &tgb.DeleteMessageParams{
		ChatID:    sent.Chat.ID,
		MessageID: sent.ID,
	})
	return err == nil
}
