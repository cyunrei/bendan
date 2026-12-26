package commands

import (
	"fmt"
	"strings"

	"github.com/go-telegram/bot/models"
	. "github.com/sxyazi/bendan/utils"
)

func Me(msg *models.Message) bool {
	if !strings.HasPrefix(msg.Text, "/me") {
		return false
	}

	message := strings.TrimSpace(msg.Text[3:])
	if message == "" {
		return false
	}

	SendText(msg.Chat.ID, fmt.Sprintf("%s %s！", SenderName(msg), message))
	return true
}
