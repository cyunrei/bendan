package boot

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"time"

	tgb "github.com/go-telegram/bot"
	"github.com/sxyazi/bendan/commands"
	. "github.com/sxyazi/bendan/utils"
)

func ServePool() {
	bot := commands.EnsureBot()
	ctx := context.Background()

	if _, err := bot.DeleteWebhook(ctx, &tgb.DeleteWebhookParams{}); err != nil {
		log.Println("Failed to delete webhook:", err)
	}

	// 长轮询：update 由库拉取后交给 EnsureBot 注册的默认 handler（即 commands.HandleCtx）。
	bot.Start(ctx)
}

func ServeHook(w http.ResponseWriter, _ *http.Request) {
	bot := commands.EnsureBot()
	ctx := context.Background()

	base := BaseURL()
	if base == "" {
		fmt.Fprint(w, "WEBHOOK_URL / VERCEL_URL 未配置")
		return
	}

	if _, err := bot.SetWebhook(ctx, &tgb.SetWebhookParams{
		URL:         base + "/hook/",
		SecretToken: Config("webhook_secret"),
	}); err != nil {
		fmt.Fprint(w, err.Error())
		return
	}

	info, err := bot.GetWebhookInfo(ctx)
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
