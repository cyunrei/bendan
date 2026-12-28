package ai

import (
	"context"
	"errors"
	"fmt"
	"testing"

	tgb "github.com/go-telegram/bot"
	"github.com/go-telegram/bot/models"
)

// fakeBot 记录收到的调用，并可让各个接口返回指定错误。
type fakeBot struct {
	draftErr error // SendRichMessageDraft 的错误
	richErr  error // SendRichMessage 的错误
	editErr  error // EditMessageText 的错误

	drafts  []*tgb.SendRichMessageDraftParams
	sent    []*tgb.SendMessageParams
	edits   []*tgb.EditMessageTextParams
	deleted []*tgb.DeleteMessageParams
	rich    []*tgb.SendRichMessageParams
	actions []*tgb.SendChatActionParams

	nextID int
}

func (b *fakeBot) SendMessage(_ context.Context, p *tgb.SendMessageParams) (*models.Message, error) {
	b.sent = append(b.sent, p)
	b.nextID++
	return &models.Message{ID: 1000 + b.nextID, Chat: models.Chat{ID: chatIDOf(p.ChatID)}}, nil
}

func (b *fakeBot) EditMessageText(_ context.Context, p *tgb.EditMessageTextParams) (*models.Message, error) {
	b.edits = append(b.edits, p)
	if b.editErr != nil {
		return nil, b.editErr
	}
	return &models.Message{ID: p.MessageID, Chat: models.Chat{ID: chatIDOf(p.ChatID)}}, nil
}

func (b *fakeBot) DeleteMessage(_ context.Context, p *tgb.DeleteMessageParams) (bool, error) {
	b.deleted = append(b.deleted, p)
	return true, nil
}

func (b *fakeBot) SendRichMessage(_ context.Context, p *tgb.SendRichMessageParams) (*models.Message, error) {
	b.rich = append(b.rich, p)
	if b.richErr != nil {
		return nil, b.richErr
	}
	b.nextID++
	return &models.Message{ID: 2000 + b.nextID, Chat: models.Chat{ID: chatIDOf(p.ChatID)}}, nil
}

func (b *fakeBot) SendRichMessageDraft(_ context.Context, p *tgb.SendRichMessageDraftParams) (bool, error) {
	b.drafts = append(b.drafts, p)
	if b.draftErr != nil {
		return false, b.draftErr
	}
	return true, nil
}

func (b *fakeBot) SendChatAction(_ context.Context, p *tgb.SendChatActionParams) (bool, error) {
	b.actions = append(b.actions, p)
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

func groupMessage() *models.Message {
	return &models.Message{ID: 7, Chat: models.Chat{ID: -42, Type: models.ChatTypeGroup}}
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

func TestProgressStreamsRichInGroup(t *testing.T) {
	useEnvConfig(t)
	t.Setenv("AI_RICH_MESSAGES", "")

	bot := &fakeBot{}
	prog := newAIProgress(context.Background(), bot, groupMessage(), "思考中…")
	if _, ok := prog.(*messageProgress); !ok {
		t.Fatalf("newAIProgress() = %T, want *messageProgress", prog)
	}
	if len(bot.rich) != 1 || bot.rich[0].RichMessage.Markdown != "思考中…" {
		t.Fatalf("rich placeholder = %+v, want %q", bot.rich, "思考中…")
	}
	if len(bot.sent) != 0 {
		t.Errorf("plain placeholder should stay unused: sent=%d", len(bot.sent))
	}

	prog.Update("**hi**")
	if len(bot.edits) != 1 || bot.edits[0].RichMessage == nil || bot.edits[0].RichMessage.Markdown != "**hi**" {
		t.Fatalf("edits = %+v, want one rich edit %q", bot.edits, "**hi**")
	}

	prog.Finish("**hi**", "", nil)

	// 最终内容只是又一次 rich edit，不该补发消息或删除占位。
	if len(bot.rich) != 1 {
		t.Errorf("rich sends = %d, want 1 (placeholder only)", len(bot.rich))
	}
	if len(bot.deleted) != 0 {
		t.Errorf("placeholder deletions = %d, want 0", len(bot.deleted))
	}
	last := bot.edits[len(bot.edits)-1]
	if last.RichMessage == nil || last.RichMessage.Markdown != "**hi**" {
		t.Errorf("final rich markdown = %+v, want %q", last.RichMessage, "**hi**")
	}
}

func TestProgressSkipsRejectedRichEdits(t *testing.T) {
	useEnvConfig(t)
	t.Setenv("AI_RICH_MESSAGES", "")

	bot := &fakeBot{editErr: fmt.Errorf("edit: %w", tgb.ErrorBadRequest)}
	prog := newAIProgress(context.Background(), bot, groupMessage(), "思考中…")

	// 半截 Markdown 被拒时跳过这一帧，连续 maxRichEditFails 次后降级为纯文本。
	for i := 0; i < maxRichEditFails; i++ {
		prog.Update("**hi")
	}
	for i, e := range bot.edits {
		if e.RichMessage == nil {
			t.Fatalf("edit %d = %+v, want rich edit before degrade", i, e)
		}
	}

	prog.Update("**hi")
	last := bot.edits[len(bot.edits)-1]
	if last.RichMessage != nil {
		t.Errorf("edit after degrade = %+v, want plain edit", last)
	}
	if last.Text != "**hi" {
		t.Errorf("plain edit text = %q, want %q", last.Text, "**hi")
	}
}

func TestProgressFinishesWithRichSendWhenEditFails(t *testing.T) {
	useEnvConfig(t)
	t.Setenv("AI_RICH_MESSAGES", "")

	bot := &fakeBot{editErr: fmt.Errorf("edit: %w", tgb.ErrorBadRequest)}
	prog := newAIProgress(context.Background(), bot, groupMessage(), "思考中…")

	prog.Finish("hi", "", nil)

	if len(bot.rich) != 2 {
		t.Fatalf("rich sends = %d, want 2 (placeholder + final)", len(bot.rich))
	}
	if len(bot.deleted) != 1 {
		t.Errorf("placeholder deletions = %d, want 1", len(bot.deleted))
	}
}

func TestProgressFallsBackToPlainPlaceholder(t *testing.T) {
	useEnvConfig(t)
	t.Setenv("AI_RICH_MESSAGES", "")

	bot := &fakeBot{richErr: fmt.Errorf("send: %w", tgb.ErrorBadRequest)}
	prog := newAIProgress(context.Background(), bot, groupMessage(), "思考中…")

	if len(bot.sent) != 1 || bot.sent[0].Text != "思考中…" {
		t.Fatalf("sent = %+v, want one plain placeholder", bot.sent)
	}

	prog.Update("hi")
	if len(bot.edits) != 1 || bot.edits[0].Text != "hi" {
		t.Fatalf("edits = %+v, want one plain edit %q", bot.edits, "hi")
	}
}

// 富文本占位因限流等临时错误发不出去时，只降级占位本身，结束时仍要再试一次富文本。
func TestProgressKeepsRichIntentOnTransientPlaceholderFailure(t *testing.T) {
	useEnvConfig(t)
	t.Setenv("AI_RICH_MESSAGES", "")

	bot := &fakeBot{richErr: fmt.Errorf("send: %w", tgb.ErrorTooManyRequests)}
	prog := newAIProgress(context.Background(), bot, groupMessage(), "思考中…")

	p, ok := prog.(*messageProgress)
	if !ok {
		t.Fatalf("newAIProgress() = %T, want *messageProgress", prog)
	}
	if p.rich {
		t.Error("placeholder should have degraded to plain text")
	}
	if !p.wantRich {
		t.Error("wantRich should stay true so the final answer is still rendered as rich text")
	}
	if len(bot.sent) != 1 || bot.sent[0].Text != "思考中…" {
		t.Errorf("sent = %+v, want one plain placeholder", bot.sent)
	}
}

// 模型什么都没返回时也要收尾，否则占位消息会永远停在“思考中…”。
func TestProgressFinishesWhenTheModelReturnsNothing(t *testing.T) {
	useEnvConfig(t)
	t.Setenv("AI_RICH_MESSAGES", "false")

	bot := &fakeBot{}
	prog := newAIProgress(context.Background(), bot, groupMessage(), "思考中…")

	prog.Finish("", "", nil)

	if len(bot.edits) != 1 || bot.edits[0].Text != emptyReply {
		t.Fatalf("edits = %+v, want the placeholder replaced by %q", bot.edits, emptyReply)
	}
}

func TestStartTypingOnlyInGroups(t *testing.T) {
	bot := &fakeBot{}

	stop := startTyping(context.Background(), bot, privateMessage())
	stop()
	if len(bot.actions) != 0 {
		t.Errorf("private chat typing actions = %d, want 0", len(bot.actions))
	}

	stop = startTyping(context.Background(), bot, groupMessage())
	if len(bot.actions) != 1 || bot.actions[0].Action != models.ChatActionTyping {
		t.Fatalf("actions = %+v, want one typing action", bot.actions)
	}

	// 停止函数可重复调用。
	stop()
	stop()
}
