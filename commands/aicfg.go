package commands

import (
	"html"
	"regexp"
	"strings"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/sxyazi/bendan/db"
)

var reAICfg = regexp.MustCompile(`(?mi)^/aicfg(?:@\w+)?(?:\s+(\S+))?\s*$`)

// AICfg 触发方式：
//
//	/aicfg              查看当前使用的 provider 与可用列表
//	/aicfg <provider>   切换当前用户使用的 provider（保存在 MongoDB）
func AICfg(msg *tgbotapi.Message) bool {
	m := reAICfg.FindStringSubmatch(msg.Text)
	if len(m) < 2 {
		return false
	}

	reg := loadAIRegistry()
	userID := aiUserID(msg)

	name := strings.TrimSpace(m[1])
	if name == "" {
		ReplyText(msg, aiProvidersText(reg, reg.resolve(userID).name))
		return true
	}

	entry, ok := reg.get(name)
	if !ok {
		ReplyText(msg, "未知的 provider：<code>"+html.EscapeString(name)+"</code>\n\n"+aiProvidersText(reg, reg.resolve(userID).name))
		return true
	}
	if userID == 0 {
		ReplyText(msg, "无法识别用户身份，未保存")
		return true
	}
	if err := db.SetAIUserProvider(userID, entry.name); err != nil {
		ReplyText(msg, "保存失败（需要配置 db_uri）："+html.EscapeString(err.Error()))
		return true
	}

	ReplyText(msg, "已切换到 <code>"+html.EscapeString(entry.name)+"</code>")
	return true
}

func aiProvidersText(reg *aiRegistry, current string) string {
	var sb strings.Builder
	sb.WriteString("当前 provider：<code>" + html.EscapeString(current) + "</code>\n")
	sb.WriteString("可用 provider：\n")

	for i, name := range reg.names() {
		entry, _ := reg.get(name)
		line := "• <code>" + html.EscapeString(name) + "</code>"
		if i == 0 {
			line += "（默认）"
		}
		if err := entry.check(); err != nil {
			line += " — " + html.EscapeString(err.Error())
		}
		if name == current {
			line += " ✓"
		}
		sb.WriteString(line + "\n")
	}

	sb.WriteString("\n用法：<code>/aicfg &lt;provider&gt;</code> 切换")
	return sb.String()
}
