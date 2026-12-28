package ai

import (
	"errors"
	"fmt"
	"html"
	"net/url"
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

// compose 拼出「正文 + 附加说明 + 来源」。没有正文时不追加来源。
func compose(text, suffix, footer string) string {
	s := text + suffix
	if footer != "" && text != "" {
		s += footer
	}
	return s
}

// plainContent 拼出单条纯文本（HTML）消息：正文 + 附加说明 + 来源。
//
// 正文不截断；需要放进单条消息时用 plainChunks 切段。
func plainContent(text, suffix string, sources []searchSource) string {
	return html.EscapeString(compose(text, suffix, formatCitationsHTML(sources)))
}

// plainChunks 把纯文本回复切成不超过单条消息上限的若干段，来源跟最后一段。
//
// 先按 rune 切原始文本再逐段转义，避免把 &amp; 这类实体从中间切开。
func plainChunks(text, suffix string, sources []searchSource) []string {
	body := text + suffix
	footer := ""
	if text != "" {
		footer = formatCitationsHTML(sources)
	}
	if body == "" && footer == "" {
		return nil
	}

	var chunks []string
	for _, part := range splitRunes(body, maxTelegramRunes) {
		chunks = append(chunks, html.EscapeString(part))
	}
	if footer == "" {
		return chunks
	}

	// 来源跟最后一段；最后一段已经写满时单独成段，避免拼在一起超限。
	if n := len(chunks); n > 0 && utf8.RuneCountInString(chunks[n-1])+utf8.RuneCountInString(footer) <= maxTelegramRunes {
		chunks[n-1] += footer
	} else {
		chunks = append(chunks, footer)
	}
	return chunks
}

// richContent 拼出富文本消息的 Markdown：正文 + 附加说明 + 来源。
func richContent(text, suffix string, sources []searchSource) string {
	return compose(truncateRich(text), suffix, formatCitationsMarkdown(sources))
}

// splitRunes 按 rune 把 s 切成每段最多 max 个字符。
func splitRunes(s string, max int) []string {
	if utf8.RuneCountInString(s) <= max {
		return []string{s}
	}

	runes := []rune(s)
	var out []string
	for len(runes) > max {
		out = append(out, string(runes[:max]))
		runes = runes[max:]
	}
	if len(runes) > 0 {
		out = append(out, string(runes))
	}
	return out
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
		// Title 与 URL 都来自第三方网页，必须转义，否则恶意标题可以注入标签。
		title := html.EscapeString(s.Title)
		if u, ok := safeCitationURL(s.URL); ok {
			fmt.Fprintf(&sb, `[%d] <a href="%s">%s</a>`, i+1, html.EscapeString(u), title)
		} else {
			fmt.Fprintf(&sb, `[%d] %s`, i+1, title)
		}
	}
	return sb.String()
}

// safeCitationURL 只接受 http/https 链接，其余（javascript:、data: 等）返回 false。
func safeCitationURL(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", false
	}
	return u.String(), true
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
	markdownTextEscaper = strings.NewReplacer(
		`\`, `\\`, `[`, `\[`, `]`, `\]`,
		`*`, `\*`, `_`, `\_`, "`", "\\`", `~`, `\~`, `>`, `\>`, `|`, `\|`,
		"\n", " ",
	)
	markdownURLEscaper = strings.NewReplacer(`\`, `\\`, `)`, `\)`, " ", "%20", `<`, "%3C", `>`, "%3E")
)

// escapeMarkdownText 转义会破坏链接文本的字符，并把换行压成空格。
func escapeMarkdownText(s string) string {
	return markdownTextEscaper.Replace(s)
}

// escapeMarkdownURL 转义链接目标里需要转义的字符。
func escapeMarkdownURL(s string) string {
	return markdownURLEscaper.Replace(s)
}
