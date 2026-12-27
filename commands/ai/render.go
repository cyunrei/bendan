package ai

import (
	"errors"
	"fmt"
	"html"
	"strings"
	"unicode/utf8"

	tgb "github.com/go-telegram/bot"
	"github.com/sxyazi/bendan/utils"
)

const (
	// maxTelegramRunes 是普通文本消息的长度上限（API 限制 4096 字符）。
	maxTelegramRunes = 3800
	// maxRichRunes 是富文本消息的长度上限（API 限制 32768 字符），给来源与附加说明留出余量。
	maxRichRunes = 32000
)

// AI 回复优先用 Telegram Rich Messages 渲染（标题、列表、表格、代码块等由
// Telegram 解析 Markdown），不可用时退回 HTML 纯文本。

// richMessagesEnabled 返回是否用富文本渲染 AI 回复。
//
// 默认开启；把 ai_rich_messages 配置成 false/0/off/no 即可整体退回纯文本。
func richMessagesEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(utils.Config("ai_rich_messages"))) {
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
	return utils.TruncateUTF8(s, maxTelegramRunes) + "…"
}

func truncateRich(s string) string {
	if utf8.RuneCountInString(s) <= maxRichRunes {
		return s
	}
	return utils.TruncateUTF8(s, maxRichRunes) + "…"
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
	// Rich Markdown 兼容 GFM，单个换行会被折叠成空格，所以用列表项保证每条来源独占一行。
	sb.WriteString("\n\n---\n来源：\n\n")
	for i, s := range sources {
		fmt.Fprintf(&sb, "- [%d] [%s](%s)\n", i+1, escapeMarkdownText(s.Title), escapeMarkdownURL(s.URL))
	}
	return strings.TrimRight(sb.String(), "\n")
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
