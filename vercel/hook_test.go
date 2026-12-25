package vercel

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const testUpdate = `{"update_id":123,"message":{"message_id":1,"chat":{"id":1},"text":"/me hi"}}`

func Test_HookHandler_RejectsGet(t *testing.T) {
	w := httptest.NewRecorder()
	HookHandler(w, httptest.NewRequest(http.MethodGet, "/hook/", nil))

	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want %d", w.Code, http.StatusMethodNotAllowed)
	}
}

func Test_HookHandler_RejectsBadSecret(t *testing.T) {
	t.Setenv("VERCEL", "1")
	t.Setenv("WEBHOOK_SECRET", "s3cret")

	req := httptest.NewRequest(http.MethodPost, "/hook/", strings.NewReader(testUpdate))
	req.Header.Set("X-Telegram-Bot-Api-Secret-Token", "wrong")

	w := httptest.NewRecorder()
	HookHandler(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want %d", w.Code, http.StatusUnauthorized)
	}
}

func Test_HookHandler_QueuesUpdate(t *testing.T) {
	t.Setenv("VERCEL", "1")
	t.Setenv("WEBHOOK_SECRET", "s3cret")
	t.Setenv("QSTASH_TOKEN", "token")
	t.Setenv("WEBHOOK_URL", "https://bot.example.com")

	var got struct {
		path    string
		body    string
		auth    string
		dedupID string
		timeout string
		retries string
	}
	qstash := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.path = r.URL.Path
		got.auth = r.Header.Get("Authorization")
		got.dedupID = r.Header.Get("Upstash-Deduplication-Id")
		got.timeout = r.Header.Get("Upstash-Timeout")
		got.retries = r.Header.Get("Upstash-Retries")

		b, _ := io.ReadAll(r.Body)
		got.body = string(b)

		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"messageId":"msg_1"}`)
	}))
	defer qstash.Close()
	t.Setenv("QSTASH_URL", qstash.URL)

	req := httptest.NewRequest(http.MethodPost, "/hook/", strings.NewReader(testUpdate))
	req.Header.Set("X-Telegram-Bot-Api-Secret-Token", "s3cret")

	w := httptest.NewRecorder()
	HookHandler(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}
	if !strings.HasSuffix(got.path, "/v2/publish/https://bot.example.com/work") {
		t.Errorf("publish path = %q", got.path)
	}
	if got.body != testUpdate {
		t.Errorf("body = %q, want %q", got.body, testUpdate)
	}
	if got.auth != "Bearer token" {
		t.Errorf("Authorization = %q, want %q", got.auth, "Bearer token")
	}
	if got.dedupID != "tg-123" {
		t.Errorf("Upstash-Deduplication-Id = %q, want %q", got.dedupID, "tg-123")
	}
	if got.timeout != "300s" {
		t.Errorf("Upstash-Timeout = %q, want %q", got.timeout, "300s")
	}
	if got.retries != "2" {
		t.Errorf("Upstash-Retries = %q, want %q", got.retries, "2")
	}
}

func Test_HookHandler_QueueFailure(t *testing.T) {
	t.Setenv("VERCEL", "1")
	t.Setenv("WEBHOOK_SECRET", "s3cret")
	t.Setenv("QSTASH_TOKEN", "token")
	t.Setenv("WEBHOOK_URL", "https://bot.example.com")

	qstash := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error":"boom"}`)
	}))
	defer qstash.Close()
	t.Setenv("QSTASH_URL", qstash.URL)

	req := httptest.NewRequest(http.MethodPost, "/hook/", strings.NewReader(testUpdate))
	req.Header.Set("X-Telegram-Bot-Api-Secret-Token", "s3cret")

	w := httptest.NewRecorder()
	HookHandler(w, req)

	// 投递失败必须让 Telegram 重投，否则 update 会静默丢失。
	if w.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", w.Code, http.StatusInternalServerError)
	}
}
