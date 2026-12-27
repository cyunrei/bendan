package types

import "time"

// AIUser represents the AI provider preference of a Telegram user.
type AIUser struct {
	UserID    int64     `bson:"userId"`
	Provider  string    `bson:"provider"`
	UpdatedAt time.Time `bson:"updatedAt"`
}

type PinnedMessage struct {
	ID        int       `bson:"id"`
	ChatID    int64     `bson:"chatId"`
	CreatedAt time.Time `bson:"createdAt"`
}
