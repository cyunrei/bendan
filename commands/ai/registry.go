package ai

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"

	"github.com/sxyazi/bendan/db"
	"github.com/sxyazi/bendan/llm"
	"github.com/sxyazi/bendan/utils"
)

// aiEntry 表示一个已配置的 provider。
type aiEntry struct {
	name        string
	provider    llm.Provider // nil 表示未配置
	err         error        // 未配置原因
	model       string
	visionModel string
}

// aiRegistry 保存所有已配置的 provider，order 的第一个为默认。
type aiRegistry struct {
	order   []string
	entries map[string]*aiEntry
}

var (
	aiRegistryOnce sync.Once
	aiRegistryInst *aiRegistry
)

// aiProviders 返回已配置的 provider 名称列表，第一个为默认。
func aiProviders() []string {
	raw := utils.Config("ai_providers")
	if strings.TrimSpace(raw) == "" {
		raw = utils.Config("ai_provider")
	}
	if strings.TrimSpace(raw) == "" {
		raw = llm.ProviderGoogle
	}

	var names []string
	seen := make(map[string]struct{})
	for _, field := range strings.FieldsFunc(raw, func(r rune) bool {
		// 兼容逗号、分号、空白分隔，以及 .config 中写成 JSON 数组的形式。
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' || r == '\r' ||
			r == '[' || r == ']' || r == '"'
	}) {
		name := llm.Normalize(field)
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}

	if len(names) == 0 {
		names = []string{llm.ProviderGoogle}
	}
	return names
}

// aiConfig 读取 provider 级别的配置：ai_<name>_<key>。
// 旧的 ai_<key>（ai_api_key / ai_model / ai_vision_model）只对 google 生效，
// 避免把 Google 的 key 误当成其他 provider 的。
func aiConfig(name, key string) string {
	if v := utils.Config("ai_" + name + "_" + key); v != "" {
		return v
	}
	if llm.IsGoogle(name) {
		return utils.Config("ai_" + key)
	}
	return ""
}

// truthy 判断配置值是否表示开启。
func truthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

func loadAIRegistry() *aiRegistry {
	aiRegistryOnce.Do(func() {
		reg := &aiRegistry{entries: make(map[string]*aiEntry)}

		for _, name := range aiProviders() {
			entry := &aiEntry{name: name}

			entry.model = aiConfig(name, "model")
			if entry.model == "" {
				entry.model = llm.DefaultModel(name)
			}
			entry.visionModel = aiConfig(name, "vision_model")
			if entry.visionModel == "" {
				entry.visionModel = llm.DefaultVisionModel(name)
			}

			apiKey := aiConfig(name, "api_key")
			if apiKey == "" {
				entry.err = fmt.Errorf("AI_%s_API_KEY 未配置", strings.ToUpper(name))
			} else if p, err := llm.New(llm.Options{
				Name:        name,
				APIKey:      apiKey,
				BaseURL:     aiConfig(name, "base_url"),
				ForceEffort: truthy(aiConfig(name, "force_effort")),
			}); err != nil {
				entry.err = err
				log.Println("AI provider", name, "initialization failed:", err)
			} else {
				entry.provider = p
			}

			reg.order = append(reg.order, name)
			reg.entries[name] = entry
		}

		aiRegistryInst = reg
	})

	return aiRegistryInst
}

func (r *aiRegistry) names() []string {
	return append([]string(nil), r.order...)
}

func (r *aiRegistry) get(name string) (*aiEntry, bool) {
	entry, ok := r.entries[llm.Normalize(name)]
	return entry, ok
}

// resolve 返回该用户应使用的 provider 与 effort 偏好：
// provider 优先用户偏好（MongoDB），否则默认（列表第一个）；effort 为空表示 auto。
func (r *aiRegistry) resolve(ctx context.Context, userID int64) (*aiEntry, string) {
	if userID != 0 {
		if u, err := db.GetAIUser(ctx, userID); err != nil {
			log.Println("Failed to read AI user preference:", err)
		} else if u != nil {
			effort := strings.ToLower(strings.TrimSpace(u.Effort))
			if strings.TrimSpace(u.Provider) != "" {
				if entry, ok := r.get(u.Provider); ok {
					return entry, effort
				}
				log.Printf("AI provider %q of user %d is not configured, falling back to default", u.Provider, userID)
			}
			if effort != "" {
				return r.defaultEntry(), effort
			}
		}
	}

	return r.defaultEntry(), ""
}

// defaultEntry 返回列表里的第一个 provider。
func (r *aiRegistry) defaultEntry() *aiEntry {
	if len(r.order) == 0 {
		return &aiEntry{name: llm.ProviderGoogle, err: errors.New("AI_PROVIDERS 未配置")}
	}
	return r.entries[r.order[0]]
}

// check 返回该 provider 不可用时的原因，可用时返回 nil。
func (e *aiEntry) check() error {
	if e.provider == nil {
		err := e.err
		if err == nil {
			err = fmt.Errorf("provider %s 未配置", e.name)
		}
		return err
	}
	if e.model == "" {
		return fmt.Errorf("AI_%s_MODEL 未配置", strings.ToUpper(e.name))
	}
	return nil
}
