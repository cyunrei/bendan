package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/sxyazi/bendan/llm"
	"github.com/sxyazi/bendan/utils"
)

const tavilyEndpoint = "https://api.tavily.com/search"

type searchSource struct {
	Title string
	URL   string
}

func tavilySearch(query string) (string, []searchSource) {
	apiKey := utils.Config("ai_search_api_key")
	if apiKey == "" {
		return "", nil
	}

	body, _ := json.Marshal(map[string]any{
		"query":       strings.TrimSpace(query),
		"max_results": 5,
		"topic":       "general",
	})
	req, err := http.NewRequest(http.MethodPost, tavilyEndpoint, bytes.NewReader(body))
	if err != nil {
		log.Println("Tavily request build failed:", err)
		return "", nil
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)

	resp, err := utils.Client.Do(req)
	if err != nil {
		log.Println("Tavily search failed:", err)
		return "", nil
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		log.Printf("Tavily search returned %d", resp.StatusCode)
		return "", nil
	}

	var data struct {
		Results []struct {
			Title   string `json:"title"`
			URL     string `json:"url"`
			Content string `json:"content"`
		} `json:"results"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
		log.Println("Tavily response parse failed:", err)
		return "", nil
	}
	if len(data.Results) == 0 {
		return "", nil
	}

	var sb strings.Builder
	sb.WriteString("以下为联网搜索结果，请基于此回答用户问题，并在引用关键事实时使用 [1][2] 等编号标注来源：\n\n")
	sources := make([]searchSource, 0, len(data.Results))
	for i, r := range data.Results {
		fmt.Fprintf(&sb, "[%d] %s\nURL: %s\n摘要: %s\n\n", i+1, r.Title, r.URL, r.Content)
		sources = append(sources, searchSource{Title: r.Title, URL: r.URL})
	}
	return sb.String(), sources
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
