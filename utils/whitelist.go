package utils

import (
	"encoding/json"

	"github.com/go-telegram/bot/models"
)

func IsAllowed(msg *models.Message) bool {
	return isAllowedByChats(msg, parseAllowedChats())
}

func isAllowedByChats(msg *models.Message, allowed []int64) bool {
	if len(allowed) == 0 {
		return true
	}
	if msg == nil {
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
