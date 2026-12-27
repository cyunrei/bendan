package ai

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	tgb "github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/sxyazi/bendan/llm"
	"github.com/sxyazi/bendan/utils"
)

func extractImage(msg *models.Message) (fileID string, mimeType string) {
	if len(msg.Photo) > 0 {
		return msg.Photo[len(msg.Photo)-1].FileID, "image/jpeg"
	}
	if msg.Document != nil && strings.HasPrefix(msg.Document.MimeType, "image/") {
		return msg.Document.FileID, msg.Document.MimeType
	}
	if msg.ReplyToMessage != nil {
		if len(msg.ReplyToMessage.Photo) > 0 {
			return msg.ReplyToMessage.Photo[len(msg.ReplyToMessage.Photo)-1].FileID, "image/jpeg"
		}
		if msg.ReplyToMessage.Document != nil && strings.HasPrefix(msg.ReplyToMessage.Document.MimeType, "image/") {
			return msg.ReplyToMessage.Document.FileID, msg.ReplyToMessage.Document.MimeType
		}
	}
	return "", ""
}

func hasImage(msg *models.Message) bool {
	id, _ := extractImage(msg)
	return id != ""
}

func downloadImage(bot *tgb.Bot, fileID string) ([]byte, string, error) {
	if bot == nil {
		return nil, "", errors.New("bot is not initialized")
	}
	file, err := bot.GetFile(context.Background(), &tgb.GetFileParams{FileID: fileID})
	if err != nil {
		return nil, "", err
	}
	rc, err := utils.DownloadFile(bot.FileDownloadLink(file))
	if err != nil {
		return nil, "", err
	}
	defer rc.Close()

	data, err := io.ReadAll(rc)
	if err != nil {
		return nil, "", err
	}

	mimeType := http.DetectContentType(data)
	if !strings.HasPrefix(mimeType, "image/") {
		mimeType = "image/jpeg"
	}
	return data, mimeType, nil
}

func analyzeImage(ctx context.Context, entry *aiEntry, imgData []byte, mimeType string, userQuery string) (string, error) {
	var prompt string
	if userQuery != "" {
		prompt = fmt.Sprintf("请详细观察并分析这张图片的内容。结合用户的问题提取并描述所有相关的细节、文字、视觉特征与场景背景：\n用户提问：%s\n\n请输出客观、详尽、准确的图片分析结果：", userQuery)
	} else {
		prompt = "请详细观察并分析这张图片的内容，包括画面主体、场景环境、可见文字与细节特征，输出客观、详尽、准确的图片分析结果："
	}

	text, err := entry.provider.Generate(ctx, llm.Request{
		Model:     entry.visionModel,
		System:    plainPrompt,
		Prompt:    prompt,
		Image:     imgData,
		ImageMIME: mimeType,
	})
	if err != nil {
		return "", err
	}
	if text == "" {
		return "", errors.New("empty response from vision model")
	}
	return text, nil
}
