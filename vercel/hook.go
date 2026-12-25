package vercel

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/sxyazi/bendan/commands"
	. "github.com/sxyazi/bendan/utils"
	"github.com/upstash/qstash-go"
)

// HookHandler 接收 Telegram 的 webhook 请求。
//
// Telegram 只等约 60 秒，超时或非 2xx 都会重投同一个 update，因此这里只做三件事：
// 校验 secret_token、把原始 update 投递给 QStash、立刻返回 200。
// 真正的处理在 WorkHandler 里异步完成。
func HookHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, MaxUpdateBody+1))
	if err != nil {
		log.Println("Failed to read webhook body:", err)
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if len(body) > MaxUpdateBody {
		log.Println("Webhook body is too large:", len(body))
		http.Error(w, "payload too large", http.StatusRequestEntityTooLarge)
		return
	}

	if secret := Config("webhook_secret"); secret != "" {
		got := r.Header.Get("X-Telegram-Bot-Api-Secret-Token")
		if subtle.ConstantTimeCompare([]byte(got), []byte(secret)) != 1 {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
	} else {
		log.Println("WEBHOOK_SECRET is not configured, webhook requests are not verified")
	}

	var meta struct {
		UpdateID int64 `json:"update_id"`
	}
	if err := json.Unmarshal(body, &meta); err != nil {
		// 无法解析的请求体无从处理，直接确认，避免 Telegram 无限重投。
		log.Println("Failed to parse webhook body:", err)
		w.WriteHeader(http.StatusOK)
		return
	}

	token := Config("qstash_token")
	if token == "" {
		// 未配置队列时退回同步处理（本地调试或尚未迁移的部署）。
		var update tgbotapi.Update
		if err := json.Unmarshal(body, &update); err != nil {
			log.Println("Failed to parse update:", err)
			w.WriteHeader(http.StatusOK)
			return
		}

		commands.HandleCtx(r.Context(), &update)
		fmt.Fprint(w, "request processed")
		return
	}

	base := BaseURL()
	if base == "" {
		log.Println("WEBHOOK_URL / VERCEL_URL is not configured")
		http.Error(w, "worker url is not configured", http.StatusInternalServerError)
		return
	}

	client := qstash.NewClientWith(qstash.Options{
		Token:  token,
		Client: &http.Client{Timeout: 10 * time.Second},
	})
	res, err := client.Publish(qstash.PublishOptions{
		Url:             base + "/work",
		Body:            string(body),
		ContentType:     "application/json",
		DeduplicationId: fmt.Sprintf("tg-%d", meta.UpdateID),
		Retries:         qstash.RetryCount(2),
		Timeout:         QStashTimeout(),
	})
	if err != nil {
		// 投递失败时返回 500，让 Telegram 重投；DeduplicationId 保证不会重复入队。
		log.Println("Failed to publish update to QStash:", err)
		http.Error(w, "queue unavailable", http.StatusInternalServerError)
		return
	}

	log.Printf("Update %d queued: %s (deduplicated: %v)", meta.UpdateID, res.MessageId, res.Deduplicated)
	w.WriteHeader(http.StatusOK)
}
