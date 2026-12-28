package ai

import (
	"strings"

	"github.com/go-telegram/bot/models"
)

// quotedText 返回一条消息可以交给 AI 当作引用内容的纯文本。
//
// bot 自己的回答是 Rich Message，Telegram 把内容放在 RichMessage.Blocks 里，
// Text 与 Caption 都是空的，所以必须回退到富文本块 —— 否则引用一条 AI 回答
// 会让模型手上什么都没有，只能凭空总结。
func quotedText(msg *models.Message) string {
	if msg == nil {
		return ""
	}
	if s := strings.TrimSpace(msg.Text); s != "" {
		return s
	}
	if s := strings.TrimSpace(msg.Caption); s != "" {
		return s
	}
	if msg.RichMessage == nil {
		return ""
	}

	var sb strings.Builder
	writeRichBlocks(&sb, msg.RichMessage.Blocks)
	return strings.TrimSpace(sb.String())
}

// writeRichBlocks 把富文本块逐个写成纯文本，块之间空一行。
//
// 每个块先写进独立的 builder 再裁掉首尾空白，这样块内部的子段（列表项、表格行、
// 图注）不需要关心自己前面有没有内容，不会和块分隔符叠出多余的空行。
func writeRichBlocks(sb *strings.Builder, blocks []models.RichBlock) {
	first := true
	for _, b := range blocks {
		var block strings.Builder
		writeRichBlock(&block, b)

		s := strings.TrimSpace(block.String())
		if s == "" {
			continue
		}
		if !first {
			sb.WriteString("\n\n")
		}
		sb.WriteString(s)
		first = false
	}
}

func writeRichBlock(sb *strings.Builder, b models.RichBlock) {
	if t := blockText(b); t != nil {
		writeRichText(sb, t)
		return
	}

	switch b.Type {
	case models.RichBlockTypeDivider:
		sb.WriteString("---")

	case models.RichBlockTypeMathematicalExpression:
		if v := b.RichBlockMathematicalExpression; v != nil {
			sb.WriteString(v.Expression)
		}

	case models.RichBlockTypeAnchor:
		if v := b.RichBlockAnchor; v != nil {
			sb.WriteString(v.Name)
		}

	case models.RichBlockTypeBlockQuotation:
		if v := b.RichBlockBlockQuotation; v != nil {
			writeRichBlocks(sb, v.Blocks)
			writeCredit(sb, v.Credit)
		}

	case models.RichBlockTypeExpandableBlockQuotation:
		if v := b.RichBlockExpandableBlockQuotation; v != nil {
			writeRichBlocks(sb, v.Blocks)
			writeCredit(sb, v.Credit)
		}

	case models.RichBlockTypeList:
		if v := b.RichBlockList; v != nil {
			writeRichList(sb, v)
		}

	case models.RichBlockTypeTable:
		if v := b.RichBlockTable; v != nil {
			writeRichTable(sb, v)
		}

	case models.RichBlockTypeDetails:
		if v := b.RichBlockDetails; v != nil {
			writeRichText(sb, &v.Summary)
			for _, sub := range v.Blocks {
				sb.WriteString("\n")
				writeRichBlock(sb, sub)
			}
		}

	case models.RichBlockTypeCollage:
		if v := b.RichBlockCollage; v != nil {
			writeSubBlocks(sb, v.Blocks)
			writeCaption(sb, v.Caption)
		}

	case models.RichBlockTypeSlideshow:
		if v := b.RichBlockSlideshow; v != nil {
			writeSubBlocks(sb, v.Blocks)
			writeCaption(sb, v.Caption)
		}

	case models.RichBlockTypeMap:
		if v := b.RichBlockMap; v != nil {
			writeCaption(sb, v.Caption)
		}

	case models.RichBlockTypeButtons:
		if v := b.RichBlockButtons; v != nil {
			for i, btn := range v.Buttons {
				if i > 0 {
					sb.WriteString(" ")
				}
				writeRichText(sb, &btn.Text)
			}
		}

	case models.RichBlockTypeAnimation:
		if v := b.RichBlockAnimation; v != nil {
			writeCaption(sb, v.Caption)
		}

	case models.RichBlockTypeAudio:
		if v := b.RichBlockAudio; v != nil {
			writeCaption(sb, v.Caption)
		}

	case models.RichBlockTypeDocument:
		if v := b.RichBlockDocument; v != nil {
			writeCaption(sb, v.Caption)
		}

	case models.RichBlockTypePhoto:
		if v := b.RichBlockPhoto; v != nil {
			writeCaption(sb, v.Caption)
		}

	case models.RichBlockTypeVideo:
		if v := b.RichBlockVideo; v != nil {
			writeCaption(sb, v.Caption)
		}

	case models.RichBlockTypeVoiceNote:
		if v := b.RichBlockVoiceNote; v != nil {
			writeCaption(sb, v.Caption)
		}

	case models.RichBlockTypeThinking:
		// 思考块是模型的推理过程而不是回答内容，引用时跳过。
	}
}

// blockText 返回简单文本块（段落、标题、代码块、页脚、引言）承载的文本。
func blockText(b models.RichBlock) *models.RichText {
	switch b.Type {
	case models.RichBlockTypeParagraph:
		if v := b.RichBlockParagraph; v != nil {
			return &v.Text
		}
	case models.RichBlockTypeSectionHeading:
		if v := b.RichBlockSectionHeading; v != nil {
			return &v.Text
		}
	case models.RichBlockTypePreformatted:
		if v := b.RichBlockPreformatted; v != nil {
			return &v.Text
		}
	case models.RichBlockTypeFooter:
		if v := b.RichBlockFooter; v != nil {
			return &v.Text
		}
	case models.RichBlockTypePullQuotation:
		if v := b.RichBlockPullQuotation; v != nil {
			return &v.Text
		}
	}
	return nil
}

// writeSubBlocks 把一个块内部的子块写成纯文本，子块之间换行。
func writeSubBlocks(sb *strings.Builder, blocks []models.RichBlock) {
	for i, b := range blocks {
		if i > 0 {
			sb.WriteString("\n")
		}
		writeRichBlock(sb, b)
	}
}

func writeRichList(sb *strings.Builder, l *models.RichBlockList) {
	for i, item := range l.Items {
		if i > 0 {
			sb.WriteString("\n")
		}
		sb.WriteString("- ")
		if item.Label != "" {
			sb.WriteString(item.Label)
			sb.WriteString(" ")
		}
		for j, b := range item.Blocks {
			if j > 0 {
				sb.WriteString(" ")
			}
			writeRichBlock(sb, b)
		}
	}
}

func writeRichTable(sb *strings.Builder, t *models.RichBlockTable) {
	for i, row := range t.Cells {
		if i > 0 {
			sb.WriteString("\n")
		}
		for j, cell := range row {
			if j > 0 {
				sb.WriteString(" | ")
			}
			writeRichText(sb, cell.Text)
		}
	}
	if t.Caption != nil {
		sb.WriteString("\n")
		writeRichText(sb, t.Caption)
	}
}

func writeCaption(sb *strings.Builder, c *models.RichBlockCaption) {
	if c == nil {
		return
	}
	sb.WriteString("\n")
	writeRichText(sb, &c.Text)
	writeCredit(sb, c.Credit)
}

func writeCredit(sb *strings.Builder, credit *models.RichText) {
	if credit == nil {
		return
	}
	sb.WriteString("\n")
	writeRichText(sb, credit)
}

func writeRichText(sb *strings.Builder, t *models.RichText) {
	if t == nil {
		return
	}

	if t.Type == "" {
		if len(t.Array) > 0 {
			for _, e := range t.Array {
				writeRichText(sb, &e)
			}
			return
		}
		sb.WriteString(t.PlainText)
		return
	}

	inner, literal := richTextInner(t)
	if inner != nil {
		writeRichText(sb, inner)
		return
	}
	sb.WriteString(literal)
}

// richTextInner 返回带格式变体里承载文本的子节点，以及没有子节点时的字面量。
//
// 链接类变体（URL、邮箱、提及等）只保留文字、丢弃目标地址：
// 引用内容是给模型读的信息，不需要还原成可点击的链接。
func richTextInner(t *models.RichText) (*models.RichText, string) {
	switch t.Type {
	case models.RichTextTypeBold:
		if v := t.RichTextBold; v != nil {
			return &v.Text, ""
		}
	case models.RichTextTypeItalic:
		if v := t.RichTextItalic; v != nil {
			return &v.Text, ""
		}
	case models.RichTextTypeUnderline:
		if v := t.RichTextUnderline; v != nil {
			return &v.Text, ""
		}
	case models.RichTextTypeStrikethrough:
		if v := t.RichTextStrikethrough; v != nil {
			return &v.Text, ""
		}
	case models.RichTextTypeSpoiler:
		if v := t.RichTextSpoiler; v != nil {
			return &v.Text, ""
		}
	case models.RichTextTypeDateTime:
		if v := t.RichTextDateTime; v != nil {
			return &v.Text, ""
		}
	case models.RichTextTypeTextMention:
		if v := t.RichTextTextMention; v != nil {
			return &v.Text, ""
		}
	case models.RichTextTypeSubscript:
		if v := t.RichTextSubscript; v != nil {
			return &v.Text, ""
		}
	case models.RichTextTypeSuperscript:
		if v := t.RichTextSuperscript; v != nil {
			return &v.Text, ""
		}
	case models.RichTextTypeMarked:
		if v := t.RichTextMarked; v != nil {
			return &v.Text, ""
		}
	case models.RichTextTypeCode:
		if v := t.RichTextCode; v != nil {
			return &v.Text, ""
		}
	case models.RichTextTypeURL:
		if v := t.RichTextURL; v != nil {
			return &v.Text, ""
		}
	case models.RichTextTypeEmailAddress:
		if v := t.RichTextEmailAddress; v != nil {
			return &v.Text, ""
		}
	case models.RichTextTypePhoneNumber:
		if v := t.RichTextPhoneNumber; v != nil {
			return &v.Text, ""
		}
	case models.RichTextTypeBankCardNumber:
		if v := t.RichTextBankCardNumber; v != nil {
			return &v.Text, ""
		}
	case models.RichTextTypeTonAddress:
		if v := t.RichTextTonAddress; v != nil {
			return &v.Text, ""
		}
	case models.RichTextTypeMention:
		if v := t.RichTextMention; v != nil {
			return &v.Text, ""
		}
	case models.RichTextTypeHashtag:
		if v := t.RichTextHashtag; v != nil {
			return &v.Text, ""
		}
	case models.RichTextTypeCashtag:
		if v := t.RichTextCashtag; v != nil {
			return &v.Text, ""
		}
	case models.RichTextTypeBotCommand:
		if v := t.RichTextBotCommand; v != nil {
			return &v.Text, ""
		}
	case models.RichTextTypeAnchorLink:
		if v := t.RichTextAnchorLink; v != nil {
			return &v.Text, ""
		}
	case models.RichTextTypeReference:
		if v := t.RichTextReference; v != nil {
			return &v.Text, ""
		}
	case models.RichTextTypeReferenceLink:
		if v := t.RichTextReferenceLink; v != nil {
			return &v.Text, ""
		}
	case models.RichTextTypeButton:
		if v := t.RichTextButton; v != nil {
			return &v.Button.Text, ""
		}
	case models.RichTextTypeCustomEmoji:
		if v := t.RichTextCustomEmoji; v != nil {
			return nil, v.AlternativeText
		}
	case models.RichTextTypeMathematicalExpression:
		if v := t.RichTextMathematicalExpression; v != nil {
			return nil, v.Expression
		}
	case models.RichTextTypeAnchor:
		if v := t.RichTextAnchor; v != nil {
			return nil, v.Name
		}
	}
	return nil, ""
}
