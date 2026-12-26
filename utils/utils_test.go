package utils

import (
	"testing"

	collect "github.com/sxyazi/go-collection"
)

func Test_NeedToIgnore(t *testing.T) {
	data := []struct {
		string
		bool
	}{
		{"RustRss_bot", false},
		{"@RustRss_bot", false},
		{"/sub@username", false},

		{"/sub@bendan_bot", false},
		{" /sub@bendan_bot xx ", false},

		{"/sub@RustRss_bot", true},
		{"/sub@RustRssBot", true},
		{" /sub@RustRssBot ", true},

		{"/sub@RustRssBot xx", true},
		{" /sub@RustRssBot xx ", true},
	}

	// 用户名带不带 @ 都应等价。
	for _, username := range []string{"bendan_bot", "@bendan_bot"} {
		for _, d := range data {
			if NeedToIgnore(username, d.string) != d.bool {
				t.Errorf("NeedToIgnore(%s, %s) = %v, want %v", username, d.string, NeedToIgnore(username, d.string), d.bool)
			}
		}
	}
}

func Test_ExtractLinks(t *testing.T) {
	var data = []struct {
		text string
		want []string
	}{
		{"https://www.google.com", []string{"https://www.google.com"}},
		{"**[link](https://t.me/)**", []string{"https://t.me/"}},
		{"**[link](https://www.bilibili.com/video/av900297685?arg1=val1)**", []string{"https://www.bilibili.com/video/av900297685?arg1=val1"}},
		{"http://localhost间中 https://127.0.0.1/@bendan_bot简中", []string{"http://localhost", "https://127.0.0.1/@bendan_bot%E7%AE%80%E4%B8%AD"}},
	}

	for _, d := range data {
		var got []string
		for _, u := range ExtractUrls(d.text) {
			got = append(got, u.String())
		}

		if !collect.Same(got, d.want) {
			t.Errorf("ExtractUrls(%s) = %v, want %v", d.text, got, d.want)
		}
	}
}
