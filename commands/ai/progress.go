package ai

import (
	"context"
	"html"
	"log"

	tgb "github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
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

// newAIProgress 按会话类型选择展示方式，占位消息发送失败时返回 nil。
func newAIProgress(ctx context.Context, bot *tgb.Bot, msg *models.Message, pending string) aiProgress {
	rich := richMessagesEnabled()

	// 私聊支持草稿：边生成边预览，不需要占位消息。
	if rich && msg.Chat.Type == models.ChatTypePrivate {
		return &draftProgress{ctx: ctx, bot: bot, msg: msg, draftID: msg.ID}
	}

	// 群组与频道没有草稿：生成期间只更新状态，结束后再发最终内容。
	// 关闭富文本时沿用旧行为，把内容流式编辑进占位消息。
	p := newMessageProgress(ctx, bot, msg, pending, !rich)
	if p == nil {
		return nil
	}
	return p
}

// draftProgress 用 sendRichMessageDraft 边生成边预览，结束时用 sendRichMessage 落库。
//
// 草稿只是 30 秒的临时预览，最终内容必须再发一次才会留在聊天里。
type draftProgress struct {
	ctx      context.Context
	bot      *tgb.Bot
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
	p.degraded = newMessageProgress(p.ctx, p.bot, p.msg, "思考中…", true)
	if p.degraded == nil {
		p.plain = true
	}
}

// messageProgress 先发一条占位消息，再把状态与最终内容编辑进去。
//
// streamContent 为 true 时沿用旧行为：把内容流式编辑进占位消息（纯文本）；
// 为 false 时生成期间只更新状态，结束后发一条富文本并删掉占位消息。
type messageProgress struct {
	ctx           context.Context
	bot           *tgb.Bot
	msg           *models.Message
	sent          *models.Message
	streamContent bool
	lastContent   string
}

func newMessageProgress(ctx context.Context, bot *tgb.Bot, msg *models.Message, pending string, streamContent bool) *messageProgress {
	sent := replyText(bot, msg, pending)
	if sent == nil {
		return nil
	}
	return &messageProgress{ctx: ctx, bot: bot, msg: msg, sent: sent, streamContent: streamContent, lastContent: pending}
}

// edit 把内容编辑进占位消息，内容没变时不重复请求（避免 “message is not modified”）。
func (p *messageProgress) edit(content string) {
	if content == p.lastContent {
		return
	}
	if editText(p.bot, p.sent, content) {
		p.lastContent = content
	}
}

func (p *messageProgress) Status(text string) {
	p.edit(text)
}

func (p *messageProgress) Update(text string) {
	if !p.streamContent || text == "" {
		return
	}
	p.edit(html.EscapeString(truncateForStream(text)))
}

func (p *messageProgress) Finish(text, suffix string, sources []searchSource) {
	if text == "" && suffix == "" && len(sources) == 0 {
		return
	}

	if !p.streamContent {
		// ctx 可能已经超时（serverless 即将回收实例），最终内容不能再跟着它取消。
		_, err := p.bot.SendRichMessage(context.WithoutCancel(p.ctx), &tgb.SendRichMessageParams{
			ChatID:          p.sent.Chat.ID,
			MessageThreadID: p.msg.MessageThreadID,
			RichMessage:     models.InputRichMessage{Markdown: richContent(text, suffix, sources)},
			ReplyParameters: &models.ReplyParameters{MessageID: p.msg.ID, AllowSendingWithoutReply: true},
		})
		if err == nil {
			deleteMessage(p.bot, p.sent)
			return
		}
		log.Println("Failed to send rich message:", err)
	}

	// 纯文本兜底：把最终内容编辑进占位消息。
	p.edit(plainContent(text, suffix, sources))
}

func (p *messageProgress) Fail(text string) {
	p.edit(html.EscapeString(text))
}

// replyText 回复一条 HTML 纯文本消息，失败时返回 nil。
func replyText(bot *tgb.Bot, msg *models.Message, text string) *models.Message {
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
func editText(bot *tgb.Bot, sent *models.Message, text string) bool {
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
func deleteMessage(bot *tgb.Bot, sent *models.Message) bool {
	_, err := bot.DeleteMessage(context.Background(), &tgb.DeleteMessageParams{
		ChatID:    sent.Chat.ID,
		MessageID: sent.ID,
	})
	return err == nil
}
