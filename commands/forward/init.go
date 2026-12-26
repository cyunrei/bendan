package forward

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"strings"
	"sync"
	"unicode/utf16"

	tgb "github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
	"github.com/sxyazi/bendan/db"
	"github.com/sxyazi/bendan/types"
	. "github.com/sxyazi/bendan/utils"
	collect "github.com/sxyazi/go-collection"
	"go.mongodb.org/mongo-driver/v2/bson"
)

var Cfg struct {
	Group struct {
		ID    string `json:"id"`
		Owner string `json:"owner"`
	} `json:"group"`
	Twitter struct {
		ConsumerKey    string `json:"consumer_key"`
		ConsumerSecret string `json:"consumer_secret"`
		UserToken      string `json:"user_token"`
		UserSecret     string `json:"user_secret"`
	}
	Mastodon struct {
		Endpoint string `json:"endpoint"`
		Token    string `json:"token"`
	} `json:"mastodon"`
	AllowedTags []string `json:"allowed_tags"`
}

func init() {
	if Config("forward_config") == "" {
		log.Println("Detected forward_config is empty! Forward func may not work!")
		return
	}
	err := json.Unmarshal([]byte(Config("forward_config")), &Cfg)
	if err != nil {
		log.Fatalf("Unmrshal forward_config failed: %s", err)
	}
}

func uploadPhotos(bot *tgb.Bot, fms []*types.ForwardedMessage, t *twitter, m *mastodon) ([2][]string, error) {
	// non-photo-group message
	if fms[0].PhotoID == "" {
		return [2][]string{}, nil
	}

	wg := sync.WaitGroup{}
	fails := false
	photos := [2][]string{make([]string, len(fms)), make([]string, len(fms))}
	for i, fm := range fms {
		wg.Add(1)
		i, fm := i, fm
		go func() {
			defer wg.Done()

			file, err := bot.GetFile(context.Background(), &tgb.GetFileParams{FileID: fm.PhotoID})
			if err != nil {
				fails = true
				return
			}

			rc, err := DownloadFile(bot.FileDownloadLink(file))
			if err != nil {
				fails = true
				return
			}
			defer rc.Close()

			buf := new(bytes.Buffer)
			photos[0][i], _ = t.uploadPhoto(io.TeeReader(rc, buf))
			photos[1][i], _ = m.uploadPhoto(buf)
			if photos[0][i] == "" || photos[1][i] == "" {
				fails = true
			}
		}()
	}

	wg.Wait()
	if fails {
		return [2][]string{}, errors.New("failed to upload photos")
	}
	return photos, nil
}

func formatText(text string, entities []models.MessageEntity) string {
	s := utf16.Encode([]rune(text))
	offset := 0
	for _, e := range entities {
		var rep []uint16
		switch e.Type {
		case models.MessageEntityTypeMention:
			username := s[e.Offset+1+offset : e.Offset+e.Length+offset]
			rep = append(utf16.Encode([]rune("https://t.me/")), username...)
		case models.MessageEntityTypeHashtag:
			tag := string(utf16.Decode(s[e.Offset+1+offset : e.Offset+e.Length+offset]))
			if collect.Contains(Cfg.AllowedTags, tag) {
				continue
			}
			rep = nil
		case models.MessageEntityTypeTextLink:
			text := s[e.Offset+offset : e.Offset+e.Length+offset]
			rep = append(text, utf16.Encode([]rune(" ("+e.URL+")"))...)
		default:
			continue
		}

		end := s[e.Offset+e.Length+offset:]
		s = append(s[:e.Offset+offset], rep...)
		s = append(s, end...)
		offset += len(rep) - e.Length
	}
	return strings.TrimSpace(string(utf16.Decode(s)))
}

func Mark(msg *models.Message) error {
	fm := &types.ForwardedMessage{
		ID:         msg.ID,
		Text:       formatText(msg.Text, msg.Entities),
		ChatID:     msg.Chat.ID,
		PhotoGroup: msg.MediaGroupID,
	}

	if fm.Text == "" {
		fm.Text = formatText(msg.Caption, msg.CaptionEntities)
	}
	if len(msg.Photo) > 0 {
		fm.PhotoID = Value(collect.Last(msg.Photo)).FileID
	}
	if fm.PhotoGroup == "" {
		fm.PhotoGroup = fmt.Sprintf("single_%d", msg.ID)
	}
	return db.AddForwarded(fm)
}

func Forward(bot *tgb.Bot, fms []*types.ForwardedMessage) (*types.ForwardedMessage, error) {
	t, m := newTwitter(), newMastodon()
	photos, err := uploadPhotos(bot, fms, t, m)
	if err != nil {
		return nil, err
	}

	first := *fms[0]
	if first.TweetID == "" {
		_ = t.Create(&first, photos[0])
	}
	if first.TootID == "" {
		_ = m.Create(&first, photos[1])
	}
	if first.TweetID == "" && first.TootID == "" {
		return nil, errors.New("failed to forward")
	}

	_ = db.UpdateForwardedByGroup(fms[0].PhotoGroup, fms[0].ChatID, &bson.M{
		"tweetId":  first.TweetID,
		"tweetUrl": first.TweetURL,
		"tootId":   first.TootID,
		"tootUrl":  first.TootURL,
	})
	if fms[0].PhotoID != "" {
		for i, fm := range fms {
			m := bson.M{}
			if fms[0].TweetID == "" {
				m["tweetPhotoId"] = photos[0][i]
			}
			if fms[0].TootID == "" {
				m["tootPhotoId"] = photos[1][i]
			}
			_ = db.UpdateForwarded(fm.ID, fm.ChatID, m)
		}
	}
	return &first, nil
}
