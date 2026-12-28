package ai

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	tgb "github.com/go-telegram/bot"
)

func TestRichMessagesEnabled(t *testing.T) {
	tests := []struct {
		value string
		want  bool
	}{
		{"", true},
		{"true", true},
		{"1", true},
		{"on", true},
		{"false", false},
		{"FALSE", false},
		{"0", false},
		{"off", false},
		{" no ", false},
	}

	for _, tt := range tests {
		t.Run(fmt.Sprintf("%q", tt.value), func(t *testing.T) {
			useEnvConfig(t)
			t.Setenv("AI_RICH_MESSAGES", tt.value)

			if got := richMessagesEnabled(); got != tt.want {
				t.Errorf("richMessagesEnabled() with AI_RICH_MESSAGES=%q = %v, want %v", tt.value, got, tt.want)
			}
		})
	}
}

func TestRichUnavailable(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"bad request", fmt.Errorf("send: %w, %s", tgb.ErrorBadRequest, "can't parse entities"), true},
		{"not found", fmt.Errorf("send: %w", tgb.ErrorNotFound), true},
		{"forbidden", fmt.Errorf("send: %w", tgb.ErrorForbidden), false},
		{"too many requests", fmt.Errorf("send: %w", tgb.ErrorTooManyRequests), false},
		{"other", errors.New("boom"), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := richUnavailable(tt.err); got != tt.want {
				t.Errorf("richUnavailable(%v) = %v, want %v", tt.err, got, tt.want)
			}
		})
	}
}

func TestFormatCitationsMarkdown(t *testing.T) {
	if got := formatCitationsMarkdown(nil); got != "" {
		t.Errorf("formatCitationsMarkdown(nil) = %q, want empty", got)
	}

	got := formatCitationsMarkdown([]searchSource{
		{Title: "A [title]", URL: "https://example.com/a)b"},
		{Title: "B\ntitle", URL: "https://example.com/b"},
	})
	want := "\n\n---\n来源：\n\n" +
		`- [1] [A \[title\]](https://example.com/a\)b)` + "\n" +
		`- [2] [B title](https://example.com/b)`
	if got != want {
		t.Errorf("formatCitationsMarkdown() =\n%q\nwant\n%q", got, want)
	}
}

func TestContentBuilders(t *testing.T) {
	sources := []searchSource{{Title: "T", URL: "https://example.com"}}

	// 没有正文时不追加来源。
	if got := plainContent("", "", sources); got != "" {
		t.Errorf("plainContent(empty) = %q, want empty", got)
	}
	if got := richContent("", "", sources); got != "" {
		t.Errorf("richContent(empty) = %q, want empty", got)
	}

	// 纯文本路径要转义 HTML。
	if got, want := plainContent("<b>x</b> & y", "", nil), "&lt;b&gt;x&lt;/b&gt; &amp; y"; got != want {
		t.Errorf("plainContent() = %q, want %q", got, want)
	}
	if got, want := plainContent("x", "\n\n[已超时截断]", nil), "x\n\n[已超时截断]"; got != want {
		t.Errorf("plainContent() = %q, want %q", got, want)
	}

	// 富文本路径保留 Markdown，并追加来源。
	want := "**x**\n\n[已超时截断]\n\n---\n来源：\n\n- [1] [T](https://example.com)"
	if got := richContent("**x**", "\n\n[已超时截断]", sources); got != want {
		t.Errorf("richContent() = %q, want %q", got, want)
	}
}

func TestTruncate(t *testing.T) {
	long := strings.Repeat("字", maxRichRunes+10)

	if got := truncateRich(long); utf8.RuneCountInString(got) != maxRichRunes+1 {
		t.Errorf("truncateRich() length = %d, want %d", utf8.RuneCountInString(got), maxRichRunes+1)
	}
	if got := truncateForStream(long); utf8.RuneCountInString(got) != maxTelegramRunes+1 {
		t.Errorf("truncateForStream() length = %d, want %d", utf8.RuneCountInString(got), maxTelegramRunes+1)
	}
	if got := truncateRich("short"); got != "short" {
		t.Errorf("truncateRich(short) = %q, want %q", got, "short")
	}
	if got := truncateForStream("short"); got != "short" {
		t.Errorf("truncateForStream(short) = %q, want %q", got, "short")
	}
}

// 来源标题与链接来自第三方网页，拼进 HTML 消息前必须转义并校验协议。
func TestFormatCitationsHTMLEscapesUntrustedSources(t *testing.T) {
	got := formatCitationsHTML([]searchSource{
		{Title: `<b>粗</b> & "引号"`, URL: "https://example.com/a?b=1&c=2"},
		{Title: "坏协议", URL: "javascript:alert(1)"},
		{Title: "无主机", URL: "not a url"},
	})

	want := "\n\n来源：\n" +
		`[1] <a href="https://example.com/a?b=1&amp;c=2">&lt;b&gt;粗&lt;/b&gt; &amp; &#34;引号&#34;</a>` + "\n" +
		`[2] 坏协议` + "\n" +
		`[3] 无主机`
	if got != want {
		t.Errorf("formatCitationsHTML() =\n%q\nwant\n%q", got, want)
	}
}

func TestEscapeMarkdownText(t *testing.T) {
	if got, want := escapeMarkdownText("a*b_c`d~e>f|g[h]i\\j\nk"), `a\*b\_c\`+"`"+`d\~e\>f\|g\[h\]i\\j k`; got != want {
		t.Errorf("escapeMarkdownText() = %q, want %q", got, want)
	}
}

func TestEscapeMarkdownURL(t *testing.T) {
	if got, want := escapeMarkdownURL("https://example.com/a b)c<d>e"), `https://example.com/a%20b\)c%3Cd%3Ee`; got != want {
		t.Errorf("escapeMarkdownURL() = %q, want %q", got, want)
	}
}

func TestPlainChunks(t *testing.T) {
	if got := plainChunks("", "", nil); got != nil {
		t.Errorf("plainChunks(empty) = %v, want nil", got)
	}

	// 短内容只有一段，且不截断。
	if got := plainChunks("hi", "", nil); len(got) != 1 || got[0] != "hi" {
		t.Errorf("plainChunks(short) = %v, want [hi]", got)
	}

	// 超长内容按上限切段，一段都不能丢。
	long := strings.Repeat("字", maxTelegramRunes+10)
	chunks := plainChunks(long, "", nil)
	if len(chunks) != 2 {
		t.Fatalf("plainChunks(long) = %d chunks, want 2", len(chunks))
	}
	if utf8.RuneCountInString(chunks[0]) != maxTelegramRunes || utf8.RuneCountInString(chunks[1]) != 10 {
		t.Errorf("plainChunks(long) lengths = %d/%d, want %d/10",
			utf8.RuneCountInString(chunks[0]), utf8.RuneCountInString(chunks[1]), maxTelegramRunes)
	}

	// 来源跟最后一段；最后一段已满时单独成段，不和正文挤在一起超限。
	sources := []searchSource{{Title: "T", URL: "https://example.com"}}
	chunks = plainChunks(long, "", sources)
	if len(chunks) != 2 || !strings.Contains(chunks[1], "来源：") {
		t.Errorf("plainChunks(long + sources) = %v, want the footer on the last chunk", chunks)
	}

	full := strings.Repeat("字", maxTelegramRunes*2)
	chunks = plainChunks(full, "", sources)
	if len(chunks) != 3 {
		t.Fatalf("plainChunks(full + sources) = %d chunks, want 3", len(chunks))
	}
	for i, c := range chunks {
		if n := utf8.RuneCountInString(c); n > maxTelegramRunes {
			t.Errorf("chunk %d has %d runes, want <= %d", i, n, maxTelegramRunes)
		}
	}
	if !strings.Contains(chunks[2], "来源：") {
		t.Errorf("plainChunks(full + sources) last chunk = %q, want the footer", chunks[2])
	}

	// 转义发生在切段之后，不会把 &amp; 从中间切开。
	chunks = plainChunks(strings.Repeat("&", maxTelegramRunes+1), "", nil)
	for i, c := range chunks {
		if strings.Contains(c, "&am") && !strings.Contains(c, "&amp;") {
			t.Errorf("chunk %d = %q, want no split entity", i, c)
		}
	}
}
