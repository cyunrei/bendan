package utils

import (
	"testing"
	"time"
)

func Test_BaseURL(t *testing.T) {
	t.Setenv("VERCEL", "1")
	t.Setenv("WEBHOOK_URL", "")
	t.Setenv("VERCEL_PROJECT_PRODUCTION_URL", "")
	t.Setenv("VERCEL_URL", "project-abc123.vercel.app")

	if got := BaseURL(); got != "https://project-abc123.vercel.app" {
		t.Errorf("BaseURL() = %q, want %q", got, "https://project-abc123.vercel.app")
	}

	t.Setenv("VERCEL_PROJECT_PRODUCTION_URL", "bendan.vercel.app")
	if got := BaseURL(); got != "https://bendan.vercel.app" {
		t.Errorf("BaseURL() = %q, want %q", got, "https://bendan.vercel.app")
	}

	t.Setenv("WEBHOOK_URL", "https://bot.example.com/")
	if got := BaseURL(); got != "https://bot.example.com" {
		t.Errorf("BaseURL() = %q, want %q", got, "https://bot.example.com")
	}

	t.Setenv("WEBHOOK_URL", "")
	t.Setenv("VERCEL_PROJECT_PRODUCTION_URL", "")
	t.Setenv("VERCEL_URL", "")
	if got := BaseURL(); got != "" {
		t.Errorf("BaseURL() = %q, want empty", got)
	}
}

func Test_WorkMax(t *testing.T) {
	t.Setenv("VERCEL", "1")

	t.Setenv("WORK_MAX_SECONDS", "")
	if got := WorkMax(); got != 240*time.Second {
		t.Errorf("WorkMax() = %v, want %v", got, 240*time.Second)
	}

	t.Setenv("WORK_MAX_SECONDS", "60")
	if got := WorkMax(); got != time.Minute {
		t.Errorf("WorkMax() = %v, want %v", got, time.Minute)
	}

	t.Setenv("WORK_MAX_SECONDS", "abc")
	if got := WorkMax(); got != 240*time.Second {
		t.Errorf("WorkMax() = %v, want %v", got, 240*time.Second)
	}
}

func Test_QStashTimeout(t *testing.T) {
	t.Setenv("VERCEL", "1")

	t.Setenv("QSTASH_TIMEOUT", "")
	if got := QStashTimeout(); got != "300s" {
		t.Errorf("QStashTimeout() = %q, want %q", got, "300s")
	}

	t.Setenv("QSTASH_TIMEOUT", "60s")
	if got := QStashTimeout(); got != "60s" {
		t.Errorf("QStashTimeout() = %q, want %q", got, "60s")
	}
}
