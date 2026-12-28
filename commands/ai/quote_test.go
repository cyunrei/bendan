package ai

import (
	"testing"

	"github.com/go-telegram/bot/models"
)

func plain(text string) models.RichText {
	return models.RichText{PlainText: text}
}

func paragraph(text string) models.RichBlock {
	return models.RichBlock{
		Type:               models.RichBlockTypeParagraph,
		RichBlockParagraph: &models.RichBlockParagraph{Text: plain(text)},
	}
}

func richMsg(blocks ...models.RichBlock) *models.Message {
	return &models.Message{RichMessage: &models.RichMessage{Blocks: blocks}}
}

func TestQuotedTextPrefersPlainFields(t *testing.T) {
	if got := quotedText(nil); got != "" {
		t.Errorf("quotedText(nil) = %q, want empty", got)
	}

	msg := &models.Message{Text: "  hello  ", Caption: "caption"}
	if got := quotedText(msg); got != "hello" {
		t.Errorf("quotedText(text) = %q, want %q", got, "hello")
	}

	msg = &models.Message{Caption: "  caption  "}
	if got := quotedText(msg); got != "caption" {
		t.Errorf("quotedText(caption) = %q, want %q", got, "caption")
	}

	if got := quotedText(&models.Message{}); got != "" {
		t.Errorf("quotedText(empty) = %q, want empty", got)
	}
}

// 引用一条富文本回答时 Text 与 Caption 都是空的，必须回退到 RichMessage.Blocks。
func TestQuotedTextFallsBackToRichMessage(t *testing.T) {
	msg := richMsg(
		models.RichBlock{
			Type: models.RichBlockTypeSectionHeading,
			RichBlockSectionHeading: &models.RichBlockSectionHeading{
				Text: plain("标题"),
			},
		},
		paragraph("正文"),
		models.RichBlock{
			Type: models.RichBlockTypeList,
			RichBlockList: &models.RichBlockList{Items: []models.RichBlockListItem{
				{Blocks: []models.RichBlock{paragraph("第一项")}},
				{Label: "要点", Blocks: []models.RichBlock{paragraph("第二项")}},
			}},
		},
		models.RichBlock{
			Type: models.RichBlockTypeTable,
			RichBlockTable: &models.RichBlockTable{Cells: [][]models.RichBlockTableCell{
				{{Text: ptr(plain("A"))}, {Text: ptr(plain("B"))}},
				{{Text: ptr(plain("1"))}, {Text: ptr(plain("2"))}},
			}},
		},
	)

	want := "标题\n\n正文\n\n- 第一项\n- 要点 第二项\n\nA | B\n1 | 2"
	if got := quotedText(msg); got != want {
		t.Errorf("quotedText() =\n%q\nwant\n%q", got, want)
	}
}

func TestQuotedTextWalksFormattedText(t *testing.T) {
	msg := richMsg(models.RichBlock{
		Type: models.RichBlockTypeParagraph,
		RichBlockParagraph: &models.RichBlockParagraph{Text: models.RichText{
			Type: models.RichTextTypeBold,
			RichTextBold: &models.RichTextBold{Text: models.RichText{Array: []models.RichText{
				plain("粗"),
				{
					Type:        models.RichTextTypeURL,
					RichTextURL: &models.RichTextURL{Text: plain("链接"), URL: "https://example.com"},
				},
				plain("尾"),
			}}},
		}},
	})

	// 链接只保留文字，不还原成可点击的目标地址。
	if got, want := quotedText(msg), "粗链接尾"; got != want {
		t.Errorf("quotedText() = %q, want %q", got, want)
	}
}

func TestQuotedTextSkipsThinkingAndEmptyBlocks(t *testing.T) {
	msg := richMsg(
		paragraph("前"),
		models.RichBlock{
			Type:              models.RichBlockTypeThinking,
			RichBlockThinking: &models.RichBlockThinking{Text: plain("模型的推理过程")},
		},
		models.RichBlock{
			Type:           models.RichBlockTypePhoto,
			RichBlockPhoto: &models.RichBlockPhoto{},
		},
		paragraph("后"),
	)

	if got, want := quotedText(msg), "前\n\n后"; got != want {
		t.Errorf("quotedText() = %q, want %q", got, want)
	}
}

func TestQuotedTextKeepsCaptionOfMediaBlock(t *testing.T) {
	msg := richMsg(models.RichBlock{
		Type: models.RichBlockTypePhoto,
		RichBlockPhoto: &models.RichBlockPhoto{
			Caption: &models.RichBlockCaption{Text: plain("图注")},
		},
	})

	if got, want := quotedText(msg), "图注"; got != want {
		t.Errorf("quotedText() = %q, want %q", got, want)
	}
}

func TestQuotedTextHandlesNestedQuotation(t *testing.T) {
	msg := richMsg(models.RichBlock{
		Type: models.RichBlockTypeBlockQuotation,
		RichBlockBlockQuotation: &models.RichBlockBlockQuotation{
			Blocks: []models.RichBlock{paragraph("引用的内容")},
			Credit: ptr(plain("—— 出处")),
		},
	})

	if got, want := quotedText(msg), "引用的内容\n—— 出处"; got != want {
		t.Errorf("quotedText() = %q, want %q", got, want)
	}
}

func ptr[T any](v T) *T { return &v }
