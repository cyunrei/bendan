package boot

import (
	"fmt"
	"net/http"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/sxyazi/bendan/commands"
	. "github.com/sxyazi/bendan/utils"
)

func ServePool() {
	bot := commands.EnsureBot()
	u := tgbotapi.NewUpdate(0)
	u.Timeout = 60

	bot.Request(&tgbotapi.DeleteWebhookConfig{})
	for update := range bot.GetUpdatesChan(u) {
		commands.Handle(&update)
	}
}

func ServeHook(w http.ResponseWriter, _ *http.Request) {
	bot := commands.EnsureBot()

	base := BaseURL()
	if base == "" {
		fmt.Fprint(w, "WEBHOOK_URL / VERCEL_URL 未配置")
		return
	}

	// tgbotapi v5.5.1 的 WebhookConfig 不支持 secret_token，这里直接调用 API。
	params := tgbotapi.Params{}
	params.AddNonEmpty("url", base+"/hook/")
	params.AddNonEmpty("secret_token", Config("webhook_secret"))
	if _, err := bot.MakeRequest("setWebhook", params); err != nil {
		fmt.Fprint(w, err.Error())
		return
	}

	info, err := bot.GetWebhookInfo()
	if err != nil {
		fmt.Fprint(w, err.Error())
		return
	}

	if info.LastErrorDate != 0 {
		fmt.Fprintf(w, "Telegram callback failed: %s", info.LastErrorMessage)
		return
	}

	if Config("webhook_secret") == "" {
		fmt.Fprintf(w, "ok - %d (pending: %d) — 警告：WEBHOOK_SECRET 未配置，/hook 未做鉴权",
			time.Now().Unix(), info.PendingUpdateCount)
		return
	}

	fmt.Fprintf(w, "ok - %d (pending: %d)", time.Now().Unix(), info.PendingUpdateCount)
}
