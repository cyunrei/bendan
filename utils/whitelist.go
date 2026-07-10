package utils

import (
	"encoding/json"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

func IsAllowed(msg *tgbotapi.Message) bool {
	return isAllowedByChats(msg, parseAllowedChats())
}

func isAllowedByChats(msg *tgbotapi.Message, allowed []int64) bool {
	if len(allowed) == 0 {
		return true
	}
	if msg.Chat == nil {
		return false
	}
	for _, id := range allowed {
		if msg.Chat.ID == id {
			return true
		}
	}
	return false
}

func parseAllowedChats() []int64 {
	var ids []int64
	if v := Config("allowed_chats"); v != "" {
		_ = json.Unmarshal([]byte(v), &ids)
	}
	return ids
}
