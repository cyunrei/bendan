package db

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/sxyazi/bendan/types"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

const aiUsersCollection = "ai_users"

// aiUserTimeout 是读写 AI 用户偏好的超时。
//
// 每次 /ai 都会读一次偏好，Mongo 抖动时不能让驱动默认的 30s server selection
// timeout 把整个回复流程拖住；调用方传来的 ctx 可能没有截止时间，所以这里再套一层。
const aiUserTimeout = 5 * time.Second

func aiUserCtx(ctx context.Context) (context.Context, context.CancelFunc) {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithTimeout(ctx, aiUserTimeout)
}

// GetAIUser returns the AI provider preference of the user,
// (nil, nil) is returned when the user has no preference yet.
func GetAIUser(ctx context.Context, userID int64) (*types.AIUser, error) {
	d := Db()
	if d == nil {
		return nil, errors.New("database is not available")
	}

	ctx, cancel := aiUserCtx(ctx)
	defer cancel()

	var record *types.AIUser
	err := d.Collection(aiUsersCollection).
		FindOne(ctx, bson.M{"userId": userID}).
		Decode(&record)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, nil
	}
	if err != nil {
		log.Println("GetAIUser error:", err)
		return nil, err
	}
	return record, nil
}

// SetAIUserProvider saves the AI provider preference of the user, creating it if absent.
func SetAIUserProvider(ctx context.Context, userID int64, provider string) error {
	d := Db()
	if d == nil {
		return errors.New("database is not available")
	}

	ctx, cancel := aiUserCtx(ctx)
	defer cancel()

	_, err := d.Collection(aiUsersCollection).UpdateOne(ctx,
		bson.M{"userId": userID},
		bson.M{"$set": bson.M{"provider": provider, "updatedAt": time.Now()}},
		options.UpdateOne().SetUpsert(true),
	)
	if err != nil {
		log.Println("SetAIUserProvider error:", err)
		return err
	}
	return nil
}

// SetAIUserEffort saves the reasoning effort preference of the user, creating it if absent.
func SetAIUserEffort(ctx context.Context, userID int64, effort string) error {
	d := Db()
	if d == nil {
		return errors.New("database is not available")
	}

	ctx, cancel := aiUserCtx(ctx)
	defer cancel()

	_, err := d.Collection(aiUsersCollection).UpdateOne(ctx,
		bson.M{"userId": userID},
		bson.M{"$set": bson.M{"effort": effort, "updatedAt": time.Now()}},
		options.UpdateOne().SetUpsert(true),
	)
	if err != nil {
		log.Println("SetAIUserEffort error:", err)
		return err
	}
	return nil
}
