package commands

import (
	"context"
	"sync"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
	. "github.com/sxyazi/bendan/utils"
)

// messageHandler 是消息处理函数的统一签名，ctx 携带本次处理的截止时间。
type messageHandler func(context.Context, *tgbotapi.Message) bool

// withoutContext 适配不需要 ctx 的处理函数。
func withoutContext(f func(*tgbotapi.Message) bool) messageHandler {
	return func(_ context.Context, msg *tgbotapi.Message) bool { return f(msg) }
}

var viaQuery = []func(*tgbotapi.InlineQuery) bool{
	PurifyViaQuery,
}

var viaMessage = []messageHandler{
	withoutContext(ForwardMark),
	withoutContext(Pin),
	withoutContext(Whoami),
	withoutContext(Me),
	withoutContext(Eval),
	AI,
	withoutContext(AICfg),
	withoutContext(Dontworry),
	withoutContext(Call),
	withoutContext(Forward),
	withoutContext(Purify),
	withoutContext(Hush),
	withoutContext(Mark),
	withoutContext(YesRight),
	withoutContext(YesIs),
	withoutContext(YesCan),
	withoutContext(YesLook),
}

// Bot 是全局共享的 Bot API 客户端，由 EnsureBot 懒加载。
var Bot *tgbotapi.BotAPI

var botOnce sync.Once

// EnsureBot 返回全局 Bot 实例。
//
// token 是固定的，进程内只需创建一次；统一在这里初始化可以避免并发请求
// （如 serverless 的并发调用）反复给 Bot 赋值造成数据竞争。
func EnsureBot() *tgbotapi.BotAPI {
	botOnce.Do(func() {
		if Bot == nil {
			Bot = CreateBot()
		}
	})
	return Bot
}

// Handle 处理一个 update，不设截止时间（用于长轮询）。
func Handle(update *tgbotapi.Update) {
	HandleCtx(context.Background(), update)
}

// HandleCtx 处理一个 update，ctx 用于给耗时操作（如 AI 生成）设置截止时间。
func HandleCtx(ctx context.Context, update *tgbotapi.Update) {
	EnsureBot()

	if update.InlineQuery != nil {
		HandleQuery(update.InlineQuery)
		return
	}

	var message *tgbotapi.Message
	if update.Message != nil {
		message = update.Message
	} else if update.ChannelPost != nil {
		message = update.ChannelPost
	} else {
		return
	}

	if NeedToIgnore(Bot, message.Text) {
		return
	}

	if !IsAllowed(message) {
		return
	}

	//log.Printf("[%s] says: %s", message.From.UserName, message.Text)
	for _, f := range viaMessage {
		if f(ctx, message) {
			break
		}
	}
}

func HandleQuery(query *tgbotapi.InlineQuery) {
	for _, f := range viaQuery {
		if f(query) {
			break
		}
	}
}
