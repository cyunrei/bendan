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

// newAIProgress 按会话类型选择展示方式，占位消息发送失败时返回 nil。
func newAIProgress(ctx context.Context, bot Bot, msg *models.Message, pending string) aiProgress {
	rich := richMessagesEnabled()

	// 私聊支持草稿：边生成边预览，不需要占位消息。
	if rich && msg.Chat.Type == models.ChatTypePrivate {
		return &draftProgress{ctx: ctx, bot: bot, msg: msg, draftID: msg.ID}
	}

	// 群组与频道没有草稿，但 editMessageText 支持 rich_message，可以靠反复编辑流式渲染。
	if rich {
		if p := newRichMessageProgress(ctx, bot, msg, pending); p != nil {
			return p
		}
	}

	// 富文本不可用或已关闭：占位消息 + 纯文本流式编辑。
	return newMessageProgress(ctx, bot, msg, pending)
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

func (p *draftProgress) Status(text string) {
	if p.degraded != nil {
		p.degraded.Status(text)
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
		p.degraded.Status(text)
	}
}

func (p *draftProgress) Update(text string) {
	if p.degraded != nil {
		p.degraded.Update(text)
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
		p.degraded.Update(text)
	}
}

func (p *draftProgress) Finish(text, suffix string, sources []searchSource) {
	if p.degraded != nil {
		p.degraded.Finish(text, suffix, sources)
		return
	}

	// ctx 可能已经超时（serverless 即将回收实例），最终内容不能再跟着它取消。
	_, err := p.bot.SendRichMessage(context.WithoutCancel(p.ctx), &tgb.SendRichMessageParams{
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
	replyText(p.bot, p.msg, plainContent(text, suffix, sources))
}

func (p *draftProgress) Fail(text string) {
	if p.degraded != nil {
		p.degraded.Fail(text)
		return
	}
	replyText(p.bot, p.msg, html.EscapeString(text))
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
	p.degraded = newMessageProgress(p.ctx, p.bot, p.msg, "思考中…")
	if p.degraded == nil {
		p.plain = true
	}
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

func newMessageProgress(ctx context.Context, bot Bot, msg *models.Message, pending string) *messageProgress {
	sent := replyText(bot, msg, pending)
	if sent == nil {
		return nil
	}
	return &messageProgress{ctx: ctx, bot: bot, msg: msg, sent: sent, lastContent: pending}
}

// newRichMessageProgress 发一条富文本占位消息，失败时返回 nil（调用方退回纯文本占位）。
func newRichMessageProgress(ctx context.Context, bot Bot, msg *models.Message, pending string) *messageProgress {
	sent, err := bot.SendRichMessage(ctx, &tgb.SendRichMessageParams{
		ChatID:          msg.Chat.ID,
		MessageThreadID: msg.MessageThreadID,
		RichMessage:     models.InputRichMessage{Markdown: pending},
		ReplyParameters: &models.ReplyParameters{MessageID: msg.ID, AllowSendingWithoutReply: true},
	})
	if err != nil {
		log.Println("Failed to send rich placeholder:", err)
		return nil
	}
	return &messageProgress{ctx: ctx, bot: bot, msg: msg, sent: sent, rich: true, wantRich: true, lastContent: pending}
}

// edit 把内容以纯文本编辑进占位消息，内容没变时不重复请求（避免 “message is not modified”）。
func (p *messageProgress) edit(content string) {
	if content == p.lastContent {
		return
	}
	if editText(p.bot, p.sent, content) {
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

	_, err := p.bot.EditMessageText(context.Background(), &tgb.EditMessageTextParams{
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
	// ctx 可能已经超时（serverless 即将回收实例），最终内容不能再跟着它取消。
	_, err := p.bot.SendRichMessage(context.WithoutCancel(p.ctx), &tgb.SendRichMessageParams{
		ChatID:          p.sent.Chat.ID,
		MessageThreadID: p.msg.MessageThreadID,
		RichMessage:     models.InputRichMessage{Markdown: richContent(text, suffix, sources)},
		ReplyParameters: &models.ReplyParameters{MessageID: p.msg.ID, AllowSendingWithoutReply: true},
	})
	if err != nil {
		log.Println("Failed to send rich message:", err)
		return false
	}
	deleteMessage(p.bot, p.sent)
	return true
}

func (p *messageProgress) Status(text string) {
	if p.rich {
		p.editRich(text)
		return
	}
	p.edit(text)
}

func (p *messageProgress) Update(text string) {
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
		return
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

	// 纯文本兜底：把最终内容编辑进占位消息。
	p.edit(plainContent(text, suffix, sources))
}

func (p *messageProgress) Fail(text string) {
	// 错误文本可能带 HTML 特殊字符，统一走纯文本编辑。
	p.edit(html.EscapeString(text))
}

// notModified 判断错误是否只是“内容没有变化”，这类错误不算失败。
func notModified(err error) bool {
	return err != nil && strings.Contains(err.Error(), "message is not modified")
}

// replyText 回复一条 HTML 纯文本消息，失败时返回 nil。
func replyText(bot Bot, msg *models.Message, text string) *models.Message {
	m, err := bot.SendMessage(context.Background(), &tgb.SendMessageParams{
		ChatID:             msg.Chat.ID,
		Text:               text,
		ParseMode:          models.ParseModeHTML,
		LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: tgb.True()},
		ReplyParameters:    &models.ReplyParameters{MessageID: msg.ID},
	})
	if err != nil {
		log.Println("Error occurred while replying text:", err)
		return nil
	}
	return m
}

// editText 编辑一条已发送的消息，返回是否成功。
func editText(bot Bot, sent *models.Message, text string) bool {
	_, err := bot.EditMessageText(context.Background(), &tgb.EditMessageTextParams{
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
func deleteMessage(bot Bot, sent *models.Message) bool {
	_, err := bot.DeleteMessage(context.Background(), &tgb.DeleteMessageParams{
		ChatID:    sent.Chat.ID,
		MessageID: sent.ID,
	})
	return err == nil
}
