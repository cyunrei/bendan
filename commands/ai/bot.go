package ai

import (
	"context"

	tgb "github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

// Bot 是本包用到的 Bot API 子集，*tgb.Bot 天然满足。
//
// 收窄成接口是为了让 progress 层的草稿与降级逻辑可以用替身驱动，而不必连真实 Bot API。
type Bot interface {
	SendMessage(ctx context.Context, params *tgb.SendMessageParams) (*models.Message, error)
	EditMessageText(ctx context.Context, params *tgb.EditMessageTextParams) (*models.Message, error)
	DeleteMessage(ctx context.Context, params *tgb.DeleteMessageParams) (bool, error)
	SendRichMessage(ctx context.Context, params *tgb.SendRichMessageParams) (*models.Message, error)
	SendRichMessageDraft(ctx context.Context, params *tgb.SendRichMessageDraftParams) (bool, error)
	SendChatAction(ctx context.Context, params *tgb.SendChatActionParams) (bool, error)
	GetFile(ctx context.Context, params *tgb.GetFileParams) (*models.File, error)
	FileDownloadLink(f *models.File) string
}

var _ Bot = (*tgb.Bot)(nil)
