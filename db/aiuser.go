package db

import (
	"errors"
	"log"
	"time"

	"github.com/sxyazi/bendan/types"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

const aiUsersCollection = "ai_users"

// GetAIUser returns the AI provider preference of the user,
// (nil, nil) is returned when the user has no preference yet.
func GetAIUser(userID int64) (*types.AIUser, error) {
	d := Db()
	if d == nil {
		return nil, errors.New("database is not available")
	}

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
func SetAIUserProvider(userID int64, provider string) error {
	d := Db()
	if d == nil {
		return errors.New("database is not available")
	}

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
func SetAIUserEffort(userID int64, effort string) error {
	d := Db()
	if d == nil {
		return errors.New("database is not available")
	}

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
