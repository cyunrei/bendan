package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/sxyazi/bendan/llm"
	"github.com/sxyazi/bendan/utils"
)

const tavilyEndpoint = "https://api.tavily.com/search"

// errSearchNotConfigured 表示没有配置搜索 key，/aiws 无从联网。
var errSearchNotConfigured = errors.New("未配置 ai_search_api_key，无法联网搜索")

type searchSource struct {
	Title string
	URL   string
}

// tavilySearch 联网检索并返回拼好的结果正文与来源列表。
//
// 没有任何结果时返回 ("", nil, nil)；出错时返回 error，让调用方能明确告诉用户
// “没搜到”和“搜挂了”的区别，而不是静默地让模型裸答。
func tavilySearch(ctx context.Context, query string) (string, []searchSource, error) {
	apiKey := utils.Config("ai_search_api_key")
	if apiKey == "" {
		return "", nil, errSearchNotConfigured
	}

	body, _ := json.Marshal(map[string]any{
		"query":       strings.TrimSpace(query),
		"max_results": 5,
		"topic":       "general",
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tavilyEndpoint, bytes.NewReader(body))
	if err != nil {
		return "", nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)

	resp, err := utils.Client.Do(req)
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", nil, fmt.Errorf("tavily search returned %d", resp.StatusCode)
	}

	var data struct {
		Results []struct {
			Title   string `json:"title"`
			URL     string `json:"url"`
			Content string `json:"content"`
		} `json:"results"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		return "", nil, err
	}
	if len(data.Results) == 0 {
		return "", nil, nil
	}

	var sb strings.Builder
	sources := make([]searchSource, 0, len(data.Results))
	for i, r := range data.Results {
		fmt.Fprintf(&sb, "[%d] %s\nURL: %s\n摘要: %s\n\n", i+1, r.Title, r.URL, r.Content)
		sources = append(sources, searchSource{Title: r.Title, URL: r.URL})
	}
	return sb.String(), sources, nil
}

func reformulateQuery(ctx context.Context, entry *aiEntry, query string) string {
	prompt := "为用户提问生成最适合联网搜索的关键词（仅返回关键词本身，不要标点、不要任何解释或前后缀）：\n\n" + query
	temp := 0.1
	text, err := entry.provider.Generate(ctx, llm.Request{
		Model:       entry.model,
		System:      plainPrompt,
		Prompt:      prompt,
		MaxTokens:   40,
		Temperature: &temp,
	})
	if err != nil {
		log.Println("Query reformulation failed:", err)
		return ""
	}

	s := strings.TrimSpace(text)
	if len(s) >= 2 {
		first, last := s[0], s[len(s)-1]
		if (first == '"' && last == '"') || (first == '`' && last == '`') {
			s = s[1 : len(s)-1]
		}
	}
	return strings.TrimSpace(strings.TrimRight(s, ".,"))
}
