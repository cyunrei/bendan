package vercel

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	"github.com/sxyazi/bendan/commands"
	"github.com/sxyazi/bendan/db"
	. "github.com/sxyazi/bendan/utils"
	"github.com/upstash/qstash-go"
)

// WorkHandler 处理 QStash 投递过来的 update。
//
// 与 HookHandler 分开的原因：Vercel 的 Go runtime 在响应返回后会冻结实例，
// 后台 goroutine 无法存活，也没有 waitUntil 或流式响应可用，
// 因此耗时处理必须放在一次独立的调用里。
func WorkHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, MaxUpdateBody+1))
	if err != nil {
		log.Println("Failed to read worker body:", err)
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if len(body) > MaxUpdateBody {
		log.Println("Worker body is too large:", len(body))
		http.Error(w, "payload too large", http.StatusRequestEntityTooLarge)
		return
	}

	// 签名 key 缺失时无法验签，而空 key 会让伪造的签名通过，因此必须拒绝。
	current, next := Config("qstash_current_signing_key"), Config("qstash_next_signing_key")
	if current == "" || next == "" {
		log.Println("QSTASH_CURRENT_SIGNING_KEY / QSTASH_NEXT_SIGNING_KEY are not configured")
		http.Error(w, "signature verification is not configured", http.StatusServiceUnavailable)
		return
	}
	if err := qstash.NewReceiver(current, next).Verify(qstash.VerifyOptions{
		Signature: r.Header.Get("Upstash-Signature"),
		Body:      string(body),
	}); err != nil {
		log.Println("QStash signature verification failed:", err)
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	var update tgbotapi.Update
	if err := json.Unmarshal(body, &update); err != nil {
		log.Println("Failed to parse update:", err)
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	// Telegram 重投与队列重试都会走到这里，靠 update_id 唯一索引保证只处理一次。
	if !db.ClaimUpdate(int64(update.UpdateID)) {
		log.Printf("Update %d has already been processed, skipping", update.UpdateID)
		w.WriteHeader(http.StatusOK)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), WorkMax())
	defer cancel()

	defer func() {
		if rec := recover(); rec != nil {
			log.Println("Worker panicked:", rec)
			// 释放占用，让 QStash 的重试可以重新处理这个 update。
			db.ReleaseUpdate(int64(update.UpdateID))
			http.Error(w, "worker failed", http.StatusInternalServerError)
		}
	}()

	commands.HandleCtx(ctx, &update)
	w.WriteHeader(http.StatusOK)
}
