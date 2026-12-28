package commands

import (
	"context"

	"github.com/go-telegram/bot/models"
	"github.com/sxyazi/bendan/commands/ai"
	. "github.com/sxyazi/bendan/utils"
)

// messageHandler 是消息处理函数的统一签名，ctx 携带本次处理的截止时间。
type messageHandler func(context.Context, *models.Message) bool

// withoutContext 适配不需要 ctx 的处理函数。
func withoutContext(f func(*models.Message) bool) messageHandler {
	return func(_ context.Context, msg *models.Message) bool { return f(msg) }
}

var viaQuery = []func(*models.InlineQuery) bool{
	PurifyViaQuery,
}

var viaMessage = []messageHandler{
	withoutContext(Pin),
	withoutContext(Whoami),
	withoutContext(Me),
	aiHandler,
	aiCfgHandler,
	withoutContext(Dontworry),
	withoutContext(Call),
	withoutContext(Purify),
	withoutContext(Hush),
	withoutContext(Mark),
	withoutContext(YesRight),
	withoutContext(YesIs),
	withoutContext(YesCan),
	withoutContext(YesLook),
}

// aiHandler 把全局 Bot 注入 commands/ai 的入口。
func aiHandler(ctx context.Context, msg *models.Message) bool {
	return ai.Handle(ctx, Bot, msg)
}

// aiCfgHandler 把全局 Bot 注入 commands/ai 的入口。
func aiCfgHandler(ctx context.Context, msg *models.Message) bool {
	return ai.HandleCfg(ctx, Bot, msg)
}

// messageText 返回消息的文本或图片说明，命令可能写在任一处。
func messageText(msg *models.Message) string {
	if msg.Text != "" {
		return msg.Text
	}
	return msg.Caption
}

// Handle 处理一个 update，不设截止时间（用于长轮询）。
func Handle(update *models.Update) {
	HandleCtx(context.Background(), update)
}

// HandleCtx 处理一个 update，ctx 用于给耗时操作（如 AI 生成）设置截止时间。
func HandleCtx(ctx context.Context, update *models.Update) {
	EnsureBot()

	if update.InlineQuery != nil {
		HandleQuery(update.InlineQuery)
		return
	}

	var message *models.Message
	if update.Message != nil {
		message = update.Message
	} else if update.ChannelPost != nil {
		message = update.ChannelPost
	} else {
		return
	}

	if NeedToIgnore(BotUsername(), messageText(message)) {
		return
	}

	if !IsAllowed(message) {
		return
	}

	//log.Printf("[%s] says: %s", message.From.Username, message.Text)
	for _, f := range viaMessage {
		if f(ctx, message) {
			break
		}
	}
}

func HandleQuery(query *models.InlineQuery) {
	for _, f := range viaQuery {
		if f(query) {
			break
		}
	}
}
