package ai

import (
	"context"
	"errors"
	"fmt"
	"testing"

	tgb "github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

// fakeBot 记录收到的调用，并可让草稿接口返回指定错误。
type fakeBot struct {
	draftErr error

	drafts  []*tgb.SendRichMessageDraftParams
	sent    []*tgb.SendMessageParams
	edits   []*tgb.EditMessageTextParams
	deleted []*tgb.DeleteMessageParams
	rich    []*tgb.SendRichMessageParams

	nextID int
}

func (b *fakeBot) SendMessage(_ context.Context, p *tgb.SendMessageParams) (*models.Message, error) {
	b.sent = append(b.sent, p)
	b.nextID++
	return &models.Message{ID: 1000 + b.nextID, Chat: models.Chat{ID: chatIDOf(p.ChatID)}}, nil
}

func (b *fakeBot) EditMessageText(_ context.Context, p *tgb.EditMessageTextParams) (*models.Message, error) {
	b.edits = append(b.edits, p)
	return &models.Message{ID: p.MessageID, Chat: models.Chat{ID: chatIDOf(p.ChatID)}}, nil
}

func (b *fakeBot) DeleteMessage(_ context.Context, p *tgb.DeleteMessageParams) (bool, error) {
	b.deleted = append(b.deleted, p)
	return true, nil
}

func (b *fakeBot) SendRichMessage(_ context.Context, p *tgb.SendRichMessageParams) (*models.Message, error) {
	b.rich = append(b.rich, p)
	return &models.Message{ID: 2000, Chat: models.Chat{ID: chatIDOf(p.ChatID)}}, nil
}

func (b *fakeBot) SendRichMessageDraft(_ context.Context, p *tgb.SendRichMessageDraftParams) (bool, error) {
	b.drafts = append(b.drafts, p)
	if b.draftErr != nil {
		return false, b.draftErr
	}
	return true, nil
}

func (b *fakeBot) GetFile(context.Context, *tgb.GetFileParams) (*models.File, error) {
	return nil, errors.New("not implemented")
}

func (b *fakeBot) FileDownloadLink(*models.File) string { return "" }

// chatIDOf 取出 params 里的 ChatID（本包只会传 int64）。
func chatIDOf(v any) int64 {
	id, _ := v.(int64)
	return id
}

func privateMessage() *models.Message {
	return &models.Message{ID: 7, Chat: models.Chat{ID: 42, Type: models.ChatTypePrivate}}
}

func TestProgressUsesDraftInPrivateChat(t *testing.T) {
	useEnvConfig(t)
	t.Setenv("AI_RICH_MESSAGES", "")

	bot := &fakeBot{}
	prog := newAIProgress(context.Background(), bot, privateMessage(), "思考中…")
	if _, ok := prog.(*draftProgress); !ok {
		t.Fatalf("newAIProgress() = %T, want *draftProgress", prog)
	}

	prog.Update("hello")

	if len(bot.drafts) != 1 || bot.drafts[0].DraftID != 7 {
		t.Fatalf("drafts = %+v, want one with DraftID 7", bot.drafts)
	}
	if len(bot.sent) != 0 || len(bot.edits) != 0 {
		t.Errorf("placeholder path should stay unused: sent=%d edits=%d", len(bot.sent), len(bot.edits))
	}
}

func TestProgressDegradesWhenDraftUnavailable(t *testing.T) {
	useEnvConfig(t)
	t.Setenv("AI_RICH_MESSAGES", "")

	bot := &fakeBot{draftErr: fmt.Errorf("send: %w", tgb.ErrorBadRequest)}
	prog := newAIProgress(context.Background(), bot, privateMessage(), "思考中…")

	prog.Update("hello")

	if len(bot.drafts) != 1 {
		t.Fatalf("draft attempts = %d, want 1", len(bot.drafts))
	}
	if len(bot.sent) != 1 || bot.sent[0].Text != "思考中…" {
		t.Fatalf("sent = %+v, want one placeholder %q", bot.sent, "思考中…")
	}
	if len(bot.edits) != 1 || bot.edits[0].Text != "hello" {
		t.Fatalf("edits = %+v, want one %q", bot.edits, "hello")
	}
	if len(bot.rich) != 0 {
		t.Errorf("rich messages = %d, want 0", len(bot.rich))
	}
}

func TestProgressInGroupSendsRichAndDropsPlaceholder(t *testing.T) {
	useEnvConfig(t)
	t.Setenv("AI_RICH_MESSAGES", "")

	bot := &fakeBot{}
	msg := &models.Message{ID: 7, Chat: models.Chat{ID: -42, Type: models.ChatTypeGroup}}

	prog := newAIProgress(context.Background(), bot, msg, "思考中…")
	if _, ok := prog.(*messageProgress); !ok {
		t.Fatalf("newAIProgress() = %T, want *messageProgress", prog)
	}
	if len(bot.sent) != 1 {
		t.Fatalf("sent = %d, want 1 placeholder", len(bot.sent))
	}

	prog.Update("hello")
	if len(bot.edits) != 0 {
		t.Errorf("group progress should not stream content into the placeholder: edits=%d", len(bot.edits))
	}

	prog.Finish("**hi**", "", []searchSource{{Title: "T", URL: "https://example.com"}})

	if len(bot.rich) != 1 {
		t.Fatalf("rich messages = %d, want 1", len(bot.rich))
	}
	if want := "**hi**\n\n---\n来源：\n[1] [T](https://example.com)"; bot.rich[0].RichMessage.Markdown != want {
		t.Errorf("rich markdown = %q, want %q", bot.rich[0].RichMessage.Markdown, want)
	}
	if len(bot.deleted) != 1 {
		t.Errorf("placeholder deletions = %d, want 1", len(bot.deleted))
	}
}
