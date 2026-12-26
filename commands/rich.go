package commands

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log"
	"strings"
	"unicode/utf8"

	tgb "github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	. "github.com/sxyazi/bendan/utils"
)

// AI 回复优先用 Telegram Rich Messages 渲染（标题、列表、表格、代码块等由
// Telegram 解析 Markdown），不可用时退回 HTML 纯文本。

// richMessagesEnabled 返回是否用富文本渲染 AI 回复。
//
// 默认开启；把 ai_rich_messages 配置成 false/0/off/no 即可整体退回纯文本。
func richMessagesEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(Config("ai_rich_messages"))) {
	case "0", "false", "off", "no":
		return false
	}
	return true
}

// richUnavailable 判断错误是否意味着富文本不可用（方法不存在，或内容无法解析）。
//
// 只有这两类错误才降级；限流、权限与网络错误不应静默改变渲染方式。
func richUnavailable(err error) bool {
	return errors.Is(err, tgb.ErrorBadRequest) || errors.Is(err, tgb.ErrorNotFound)
}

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
func newAIProgress(ctx context.Context, msg *models.Message, pending string) aiProgress {
	rich := richMessagesEnabled()

	// 私聊支持草稿：边生成边预览，不需要占位消息。
	if rich && msg.Chat.Type == models.ChatTypePrivate {
		return &draftProgress{ctx: ctx, msg: msg, draftID: msg.ID}
	}

	// 群组与频道没有草稿：生成期间只更新状态，结束后再发最终内容。
	// 关闭富文本时沿用旧行为，把内容流式编辑进占位消息。
	p := newMessageProgress(ctx, msg, pending, !rich)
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
	_, err := Bot.SendRichMessage(context.WithoutCancel(p.ctx), &tgb.SendRichMessageParams{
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
	ReplyText(p.msg, plainContent(text, suffix, sources))
}

func (p *draftProgress) Fail(text string) {
	if p.degraded != nil {
		p.degraded.Fail(text)
		return
	}
	ReplyText(p.msg, html.EscapeString(text))
}

// sendDraft 刷新一次草稿，返回 false 表示富文本草稿不可用、调用方应当降级。
func (p *draftProgress) sendDraft(text string) bool {
	if text == "" || text == p.lastSent {
		return true
	}

	_, err := Bot.SendRichMessageDraft(p.ctx, &tgb.SendRichMessageDraftParams{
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
	p.degraded = newMessageProgress(p.ctx, p.msg, "思考中…", true)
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
	msg           *models.Message
	sent          *models.Message
	streamContent bool
	lastContent   string
}

func newMessageProgress(ctx context.Context, msg *models.Message, pending string, streamContent bool) *messageProgress {
	sent := ReplyText(msg, pending)
	if sent == nil {
		return nil
	}
	return &messageProgress{ctx: ctx, msg: msg, sent: sent, streamContent: streamContent, lastContent: pending}
}

// edit 把内容编辑进占位消息，内容没变时不重复请求（避免 “message is not modified”）。
func (p *messageProgress) edit(content string) {
	if content == p.lastContent {
		return
	}
	if EditText(p.sent, content) {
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
		_, err := Bot.SendRichMessage(context.WithoutCancel(p.ctx), &tgb.SendRichMessageParams{
			ChatID:          p.sent.Chat.ID,
			MessageThreadID: p.msg.MessageThreadID,
			RichMessage:     models.InputRichMessage{Markdown: richContent(text, suffix, sources)},
			ReplyParameters: &models.ReplyParameters{MessageID: p.msg.ID, AllowSendingWithoutReply: true},
		})
		if err == nil {
			DeleteMessage(p.sent)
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

// plainContent 拼出纯文本（HTML）消息：正文 + 附加说明 + 来源。
func plainContent(text, suffix string, sources []searchSource) string {
	s := html.EscapeString(truncateForStream(text + suffix))
	if footer := formatCitationsHTML(sources); footer != "" && text != "" {
		s += footer
	}
	return s
}

// richContent 拼出富文本消息的 Markdown：正文 + 附加说明 + 来源。
func richContent(text, suffix string, sources []searchSource) string {
	s := truncateRich(text) + suffix
	if footer := formatCitationsMarkdown(sources); footer != "" && text != "" {
		s += footer
	}
	return s
}

func truncateForStream(s string) string {
	if utf8.RuneCountInString(s) <= maxTelegramRunes {
		return s
	}
	return TruncateUTF8(s, maxTelegramRunes) + "…"
}

func truncateRich(s string) string {
	if utf8.RuneCountInString(s) <= maxRichRunes {
		return s
	}
	return TruncateUTF8(s, maxRichRunes) + "…"
}

func formatCitationsHTML(sources []searchSource) string {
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

func formatCitationsMarkdown(sources []searchSource) string {
	if len(sources) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("\n\n---\n来源：\n")
	for i, s := range sources {
		if i > 0 {
			sb.WriteString("\n")
		}
		fmt.Fprintf(&sb, "[%d] [%s](%s)", i+1, escapeMarkdownText(s.Title), escapeMarkdownURL(s.URL))
	}
	return sb.String()
}

var (
	markdownTextEscaper = strings.NewReplacer(`\`, `\\`, `[`, `\[`, `]`, `\]`, "\n", " ")
	markdownURLEscaper  = strings.NewReplacer(`\`, `\\`, `)`, `\)`)
)

// escapeMarkdownText 转义会破坏链接文本的字符，并把换行压成空格。
func escapeMarkdownText(s string) string {
	return markdownTextEscaper.Replace(s)
}

// escapeMarkdownURL 转义链接目标里需要转义的字符。
func escapeMarkdownURL(s string) string {
	return markdownURLEscaper.Replace(s)
}
