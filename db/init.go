package db

import (
	"context"
	. "github.com/sxyazi/bendan/utils"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"log"
	"sync"
)

var ctx = context.TODO()
var client *mongo.Client
var db *mongo.Database
var connectOnce = sync.Once{}

func Db() *mongo.Database {
	connectOnce.Do(func() {
		var err error
		client, err = mongo.Connect(options.Client().ApplyURI(Config("db_uri")))
		if err != nil {
			log.Println("Database initialization failed:", err)
			log.Println("Database is disabled! Some database features may cause bot errors when called!")
			return
		}

		db = client.Database(Config("db_name"))
	})
	return db
}

// Indexes 建立各集合需要的索引。
//
// 不先 DropAll：CreateMany 对已存在的同名同定义索引是幂等的，而删掉唯一索引
// 会让约束出现一段空窗，期间可能写进重复数据。
func Indexes() {
	d := Db()
	if d == nil {
		return
	}

	// Indexes for pinned
	if _, err := d.Collection("pinned").Indexes().CreateMany(ctx, []mongo.IndexModel{
		{
			Keys:    bson.D{{Key: "chatId", Value: 1}, {Key: "id", Value: 1}},
			Options: options.Index().SetUnique(true),
		},
	}); err != nil {
		log.Println("Failed to create pinned indexes:", err)
	}

	// Indexes for ai_users
	if _, err := d.Collection(aiUsersCollection).Indexes().CreateMany(ctx, []mongo.IndexModel{
		{
			Keys:    bson.D{{Key: "userId", Value: 1}},
			Options: options.Index().SetUnique(true),
		},
	}); err != nil {
		log.Println("Failed to create ai_users indexes:", err)
	}

	// Indexes for updates
	if _, err := d.Collection(updatesCollection).Indexes().CreateMany(ctx, []mongo.IndexModel{
		{
			Keys:    bson.D{{Key: "updateId", Value: 1}},
			Options: options.Index().SetUnique(true),
		},
		{
			Keys:    bson.D{{Key: "createdAt", Value: 1}},
			Options: options.Index().SetExpireAfterSeconds(updateTTLSeconds),
		},
	}); err != nil {
		log.Println("Failed to create updates indexes:", err)
	}
}
