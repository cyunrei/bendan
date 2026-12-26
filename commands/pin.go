package commands

import (
	"context"
	"log"

	tgb "github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/sxyazi/bendan/db"
	"github.com/sxyazi/bendan/types"
)

func unpinOldMessages(chatID int64) {
	messages, err := db.GetPinned(chatID)
	if err != nil {
		return
	}

	if len(messages) <= 10 {
		return
	}

	for _, message := range messages[10:] {
		if _, err := Bot.UnpinChatMessage(context.Background(), &tgb.UnpinChatMessageParams{
			ChatID:    chatID,
			MessageID: message.ID,
		}); err == nil {
			db.RemovePinned(message.ID, message.ChatID)
		}
	}
}

func Pin(msg *models.Message) bool {
	if msg.Text != "//pin" || msg.ReplyToMessage == nil {
		return false
	}

	err := db.AddPinned(&types.PinnedMessage{
		ID:     msg.ReplyToMessage.ID,
		ChatID: msg.Chat.ID,
	})
	if err != nil {
		ReplyText(msg, "It seems pinned already")
		return true
	}

	_, err = Bot.PinChatMessage(context.Background(), &tgb.PinChatMessageParams{
		ChatID:              msg.Chat.ID,
		MessageID:           msg.ReplyToMessage.ID,
		DisableNotification: true,
	})

	if err != nil {
		log.Println("Error pinning message:", err)

		db.RemovePinned(msg.ReplyToMessage.ID, msg.Chat.ID)
		ReplyText(msg, "Check if the rights are enough in the chat")
	}

	unpinOldMessages(msg.Chat.ID)
	return true
}
