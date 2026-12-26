package commands

import (
	"context"
	"log"

	tgb "github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

func SendText(chat int64, text string) *models.Message {
	m, err := Bot.SendMessage(context.Background(), &tgb.SendMessageParams{
		ChatID:             chat,
		Text:               text,
		ParseMode:          models.ParseModeHTML,
		LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: tgb.True()},
	})
	if err != nil {
		log.Println("Error occurred while replying text:", err)
		return nil
	}
	return m
}

func ReplyText(msg *models.Message, text string) *models.Message {
	m, err := Bot.SendMessage(context.Background(), &tgb.SendMessageParams{
		ChatID:             msg.Chat.ID,
		Text:               text,
		ParseMode:          models.ParseModeHTML,
		LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: tgb.True()},
		ReplyParameters:    &models.ReplyParameters{MessageID: msg.ID},
	})
	if err != nil {
		log.Println("Error occurred while replying text:", err)
		return nil
	}
	return m
}

func EditText(sent *models.Message, text string) bool {
	_, err := Bot.EditMessageText(context.Background(), &tgb.EditMessageTextParams{
		ChatID:             sent.Chat.ID,
		MessageID:          sent.ID,
		Text:               text,
		ParseMode:          models.ParseModeHTML,
		LinkPreviewOptions: &models.LinkPreviewOptions{IsDisabled: tgb.True()},
	})
	if err != nil {
		log.Println("Error occurred while editing text:", err)
	}
	return err == nil
}

func DeleteMessage(sent *models.Message) bool {
	_, err := Bot.DeleteMessage(context.Background(), &tgb.DeleteMessageParams{
		ChatID:    sent.Chat.ID,
		MessageID: sent.ID,
	})
	return err == nil
}

func RespondInlineQuery(id string, result models.InlineQueryResult) bool {
	_, err := Bot.AnswerInlineQuery(context.Background(), &tgb.AnswerInlineQueryParams{
		InlineQueryID: id,
		Results:       []models.InlineQueryResult{result},
		CacheTime:     60,
		IsPersonal:    true,
	})
	if err != nil {
		log.Println("Error occurred while responding inline query:", err)
		return false
	}
	return true
}

// forwardedFromChannel 判断消息是否转发自频道。
func forwardedFromChannel(msg *models.Message) bool {
	return msg.ForwardOrigin != nil && msg.ForwardOrigin.Type == models.MessageOriginTypeChannel
}

// forwardedFromChat 判断消息是否转发自频道或群组。
func forwardedFromChat(msg *models.Message) bool {
	if msg.ForwardOrigin == nil {
		return false
	}
	switch msg.ForwardOrigin.Type {
	case models.MessageOriginTypeChannel, models.MessageOriginTypeChat:
		return true
	}
	return false
}
