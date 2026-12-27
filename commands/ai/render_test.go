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
