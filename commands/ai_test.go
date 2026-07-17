package commands

import (
	"regexp"
	"testing"
)

func Test_formatCitations(t *testing.T) {
	var data = []struct {
		name string
		src  []searchSource
		want string
	}{
		{"empty", nil, ""},
		{"single", []searchSource{{"Foo", "https://example.com/foo"}}, "\n\n来源：\n[1] <a href=\"https://example.com/foo\">Foo</a>"},
		{"multi", []searchSource{
			{"A", "https://a.test"},
			{"B", "https://b.test"},
		}, "\n\n来源：\n[1] <a href=\"https://a.test\">A</a>\n[2] <a href=\"https://b.test\">B</a>"},
		{"title rendered raw (no html escape)", []searchSource{{"<b>News</b>", "https://x.test"}}, "\n\n来源：\n[1] <a href=\"https://x.test\"><b>News</b></a>"},
		{"url rendered raw (no html escape)", []searchSource{{"T", "raw\"url"}}, "\n\n来源：\n[1] <a href=\"raw\"url\">T</a>"},
	}

	for _, d := range data {
		t.Run(d.name, func(t *testing.T) {
			if got := formatCitations(d.src); got != d.want {
				t.Errorf("formatCitations = %q, want %q", got, d.want)
			}
		})
	}
}

func Test_cleanReformulation(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", ""},
		{"whitespace only", "   \n  ", ""},
		{"plain", "Beijing weather today", "Beijing weather today"},
		{"chinese", "北京 天气预报", "北京 天气预报"},
		{"first line only", "Beijing weather\nShanghai traffic", "Beijing weather"},
		{"bullet dash", "- Beijing weather", "Beijing weather"},
		{"bullet star", "* Beijing weather", "Beijing weather"},
		{"bullet unicode", "• Beijing weather", "Beijing weather"},
		{"bullet middot", "· Beijing weather", "Beijing weather"},
		{"double quoted", `"Beijing weather"`, "Beijing weather"},
		{"code quoted", "`Beijing weather`", "Beijing weather"},
		{"trailing period", "Beijing weather.", "Beijing weather"},
		{"trailing comma", "Beijing weather,", "Beijing weather"},
		{"list then newline kept", "- Beijing weather\n- Shanghai", "Beijing weather"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := cleanReformulation(c.in); got != c.want {
				t.Errorf("cleanReformulation(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

func Test_ai_regexes_no_conflict(t *testing.T) {
	cases := []struct {
		name      string
		re        *regexp.Regexp
		input     string
		wantMatch bool
	}{
		{"reAI matches /ai", reAI, "/ai 你好", true},
		{"reAI skips /aiws", reAI, "/aiws 你好", false},
		{"reAI rejects trailing whitespace only", reAI, "/ai ", false},
		{"reAIWS matches /aiws", reAIWS, "/aiws 你好", true},
		{"reAIWS skips /ai", reAIWS, "/ai 你好", false},
		{"reAIWS rejects trailing whitespace only", reAIWS, "/aiws ", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			matches := c.re.FindStringSubmatch(c.input)
			got := len(matches) >= 2
			if got != c.wantMatch {
				t.Errorf("%v on %q: got match=%v, want %v", c.re, c.input, got, c.wantMatch)
			}
		})
	}
}
