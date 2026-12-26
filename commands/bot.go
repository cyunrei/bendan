package commands

import (
	"context"
	"log"
	"sync"
	"time"

	tgb "github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	. "github.com/sxyazi/bendan/utils"
)

// Bot 是全局共享的 Bot API 客户端，由 EnsureBot 懒加载。
var Bot *tgb.Bot

// botUsername 保存 getMe 返回的本 bot 用户名（不含 @）。
//
// 库内部也缓存了用户名，但不导出；NeedToIgnore 需要它来判断命令是否是发给别的 bot。
var botUsername string

var botOnce sync.Once

// EnsureBot 返回全局 Bot 实例。
//
// token 是固定的，进程内只需创建一次；统一在这里初始化可以避免并发请求
// （如 serverless 的并发调用）反复给 Bot 赋值造成数据竞争。
func EnsureBot() *tgb.Bot {
	botOnce.Do(func() {
		if Bot != nil {
			return
		}

		// 默认 handler 接管所有 update，长轮询与 webhook 两条链路都走 HandleCtx；
		// WithNotAsyncHandlers 让一条 update 处理完再取下一条，保持原有的顺序语义。
		b, err := tgb.New(Config("bot_token"),
			tgb.WithSkipGetMe(),
			tgb.WithNotAsyncHandlers(),
			tgb.WithDefaultHandler(func(ctx context.Context, _ *tgb.Bot, update *models.Update) {
				HandleCtx(ctx, update)
			}),
		)
		if err != nil {
			log.Panic(err)
		}

		// 库不导出它内部缓存的用户名，这里自己调一次 getMe（New 已用 WithSkipGetMe 跳过）。
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		me, err := b.GetMe(ctx)
		if err != nil {
			log.Panic(err)
		}
		log.Printf("Authorized on account %s", me.Username)

		Bot, botUsername = b, me.Username
	})
	return Bot
}

// BotID 返回本 bot 的用户 ID。
func BotID() int64 {
	return Bot.ID()
}

// BotUsername 返回本 bot 的用户名（不含 @）。
func BotUsername() string {
	return botUsername
}
