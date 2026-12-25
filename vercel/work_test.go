package vercel

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func Test_WorkHandler_RejectsGet(t *testing.T) {
	w := httptest.NewRecorder()
	WorkHandler(w, httptest.NewRequest(http.MethodGet, "/work", nil))

	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("status = %d, want %d", w.Code, http.StatusMethodNotAllowed)
	}
}

func Test_WorkHandler_RequiresSigningKeys(t *testing.T) {
	t.Setenv("VERCEL", "1")
	t.Setenv("QSTASH_CURRENT_SIGNING_KEY", "")
	t.Setenv("QSTASH_NEXT_SIGNING_KEY", "")

	w := httptest.NewRecorder()
	WorkHandler(w, httptest.NewRequest(http.MethodPost, "/work", strings.NewReader(testUpdate)))

	// 空 key 会让伪造的签名通过，缺少配置时必须拒绝而不是放行。
	if w.Code != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want %d", w.Code, http.StatusServiceUnavailable)
	}
}

func Test_WorkHandler_RejectsBadSignature(t *testing.T) {
	t.Setenv("VERCEL", "1")
	t.Setenv("QSTASH_CURRENT_SIGNING_KEY", "current")
	t.Setenv("QSTASH_NEXT_SIGNING_KEY", "next")

	req := httptest.NewRequest(http.MethodPost, "/work", strings.NewReader(testUpdate))
	req.Header.Set("Upstash-Signature", "not-a-jwt")

	w := httptest.NewRecorder()
	WorkHandler(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want %d", w.Code, http.StatusUnauthorized)
	}
}
