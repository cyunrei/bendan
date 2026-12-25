package db

import (
	"context"
	"log"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
)

const updatesCollection = "updates"

// updateTTLSeconds 是 update_id 记录的保留时长（48 小时），
// 覆盖 Telegram 最长 24 小时的重投窗口。
const updateTTLSeconds = 172800

// ClaimUpdate 尝试占用一个 update_id，返回 true 表示本次调用获得了处理权。
//
// 记录已存在（Telegram 重投或队列重试）时返回 false，调用方应直接确认而不重复处理。
// 数据库不可用时放行（返回 true），避免消息被静默吞掉。
func ClaimUpdate(updateID int64) bool {
	d := Db()
	if d == nil {
		log.Println("ClaimUpdate: database is not available, deduplication is disabled")
		return true
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err := d.Collection(updatesCollection).InsertOne(ctx, bson.M{
		"updateId":  updateID,
		"createdAt": time.Now(),
	})
	if mongo.IsDuplicateKeyError(err) {
		return false
	}
	if err != nil {
		log.Println("ClaimUpdate error:", err)
		return true
	}
	return true
}

// ReleaseUpdate 释放 update_id，使后续重试可以重新处理该 update。
func ReleaseUpdate(updateID int64) {
	d := Db()
	if d == nil {
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if _, err := d.Collection(updatesCollection).DeleteOne(ctx, bson.M{"updateId": updateID}); err != nil {
		log.Println("ReleaseUpdate error:", err)
	}
}
