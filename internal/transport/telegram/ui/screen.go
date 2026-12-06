package ui

import (
	"html"
	"strings"

	"imsub/internal/transport/telegram/client"

	"github.com/mymmrac/telego"
	tu "github.com/mymmrac/telego/telegoutil"
)

// HTML is pre-rendered Telegram HTML. Dynamic plain text must be escaped before
// it is converted to HTML.
type HTML string

// TrustedHTML marks a string as already-safe Telegram HTML.
func TrustedHTML(s string) HTML {
	return HTML(s)
}

// EscapeHTML escapes plain text for use in Telegram HTML fields.
func EscapeHTML(s string) HTML {
	return HTML(html.EscapeString(s))
}

// Screen renders a Telegram message using a fixed high-level structure.
type Screen struct {
	Header            HeaderSection
	Requirements      RequirementsSection
	Details           DetailsSection
	Body              []BodySection
	Tables            []TableSection
	Quotes            []ExpandableQuote
	Documents         []DocumentSection
	RichBlocks        []telego.InputRichBlock
	DetailsAsTable    bool
	Actions           []ActionGroup
	Navigation        []NavigationItem
	DisablePreview    bool
	Rich              bool
	InlineRichButtons bool
}

// TableSection is a native rich-message table.
type TableSection struct {
	Caption  string
	Headers  []string
	Rows     [][]string
	Bordered bool
	Striped  bool
	Compact  bool
}

// ExpandableQuote is a collapsible quotation rendered via <blockquote expandable>
// (supported in both standard HTML messages and Rich Messages).
type ExpandableQuote struct {
	Text   string
	Credit string
}

// DocumentSection embeds a document in a rich message.
type DocumentSection struct {
	File    telego.InputFile
	Caption string
}

// HeaderSection is the emoji-and-title heading rendered at the top of a screen.
type HeaderSection struct {
	Emoji string
	Title string
	// NoticeHTML and BodyHTML are inserted as Telegram HTML. Callers must escape
	// dynamic values before building these fields.
	NoticeHTML HTML
	BodyHTML   HTML
}

// DetailsSection lists label/value detail lines under an optional title.
type DetailsSection struct {
	Title string
	Items []DetailItem
}

// RequirementsSection lists requirement bullet lines under an optional title.
type RequirementsSection struct {
	Title string
	Items []RequirementItem
}

// DetailItem is one label/value line in a DetailsSection.
type DetailItem struct {
	Label string
	// ValueHTML is inserted as Telegram HTML. Callers must escape dynamic values.
	ValueHTML HTML
}

// RequirementState describes how a requirement line is rendered.
type RequirementState string

// Requirement states map to the bullet prefix rendered for each item.
const (
	RequirementStateReady     RequirementState = "ready"
	RequirementStateBlocked   RequirementState = "blocked"
	RequirementStateAttention RequirementState = "attention"
)

// RequirementItem is one requirement line in a RequirementsSection.
type RequirementItem struct {
	Label string
	State RequirementState
	// DetailHTML is inserted as Telegram HTML. Callers must escape dynamic values.
	DetailHTML HTML
}

// BodySection is a free-form HTML block rendered under an optional title.
type BodySection struct {
	Title string
	// TextHTML is inserted as Telegram HTML. Callers must escape dynamic values.
	TextHTML HTML
}

// ActionKind selects the inline button type used for an ActionItem.
type ActionKind string

// Action kinds map to callback, URL, copy-text, and Web App inline buttons.
const (
	ActionKindCallback ActionKind = "callback"
	ActionKindURL      ActionKind = "url"
	ActionKindCopy     ActionKind = "copy"
	ActionKindWebApp   ActionKind = "webapp"
)

// Button styles forwarded to Telegram inline-keyboard and rich-message buttons.
const (
	StylePrimary = "primary"
	StyleSuccess = "success"
	StyleDanger  = "danger"
	StyleLink    = "link"
)

// Action-row alignments supported by Telegram rich-message button rows.
const (
	AlignLeft   = "left"
	AlignCenter = "center"
	AlignRight  = "right"
)

// ActionItem is one inline keyboard button in an ActionGroup.
type ActionItem struct {
	Kind        ActionKind
	Label       string
	Target      string
	IconEmojiID string
	Style       string
	Available   bool
	Disabled    bool
	Reason      string
}

// ActionGroup is one keyboard row of action buttons.
type ActionGroup struct {
	Items []ActionItem
	Align string
}

// NavigationItem is a back-style navigation button rendered after actions.
type NavigationItem struct {
	Label  string
	Target string
}

// RenderedScreen is the Telegram-ready output of RenderScreen.
type RenderedScreen struct {
	Text string
	Opts client.MessageOptions
}

// RenderScreen renders a Screen to Telegram-ready text and message options.
func RenderScreen(screen Screen) RenderedScreen {
	text := renderScreenText(screen)
	rendered := RenderedScreen{
		Text: text,
		Opts: client.MessageOptions{
			Markup:         renderActionMarkup(screen.Actions, screen.Navigation),
			DisablePreview: screen.DisablePreview,
		},
	}
	if screen.Rich {
		richMessage := renderRichMessage(screen)
		rendered.Opts.RichMessage = &richMessage
		if screen.InlineRichButtons {
			rendered.Opts.Markup = nil
		}
	}
	return rendered
}

func renderScreenText(screen Screen) string {
	parts := make([]string, 0, 8)
	if header := renderHeader(screen.Header); header != "" {
		parts = append(parts, header)
	}
	if section := renderRequirementsSection(screen.Requirements); section != "" {
		parts = append(parts, section)
	}
	if section := renderDetailsSection(screen.Details); section != "" {
		parts = append(parts, section)
	}
	for _, body := range screen.Body {
		if section := renderBodySection(body); section != "" {
			parts = append(parts, section)
		}
	}
	for _, table := range screen.Tables {
		if fallback := renderTableTextFallback(table); fallback != "" {
			parts = append(parts, fallback)
		}
	}
	for _, quote := range screen.Quotes {
		if q := renderExpandableQuote(quote); q != "" {
			parts = append(parts, q)
		}
	}
	return strings.Join(parts, "\n\n")
}

func renderHeader(header HeaderSection) string {
	emoji := strings.TrimSpace(header.Emoji)
	title := strings.TrimSpace(header.Title)
	if emoji == "" || title == "" {
		return ""
	}
	lines := collectLines(renderHeaderTitle(emoji, title), string(header.BodyHTML))
	if len(lines) == 0 {
		return ""
	}
	text := strings.Join(lines, "\n\n")
	if notice := strings.TrimSpace(string(header.NoticeHTML)); notice != "" {
		return notice + "\n\n" + text
	}
	return text
}

func renderHeaderTitle(emoji, title string) string {
	return emoji + " <b>" + html.EscapeString(title) + "</b>"
}

func renderSectionTitle(title string) string {
	title = strings.TrimSpace(title)
	if title == "" {
		return ""
	}
	return "<b>" + html.EscapeString(title) + "</b>"
}

func renderDetailsSection(section DetailsSection) string {
	return renderLabelValueSection(section.Title, mapDetailItems(section.Items))
}

func renderRequirementsSection(section RequirementsSection) string {
	lines := make([]string, 0, len(section.Items)+1)
	for _, item := range section.Items {
		line := strings.TrimSpace(renderRequirementItem(item))
		if line == "" {
			continue
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return ""
	}
	if title := renderSectionTitle(section.Title); title != "" {
		lines = append([]string{title}, lines...)
	}
	return strings.Join(lines, "\n")
}

func renderRequirementItem(item RequirementItem) string {
	label := strings.TrimSpace(item.Label)
	detail := strings.TrimSpace(string(item.DetailHTML))
	if label == "" && detail == "" {
		return ""
	}
	prefix := "•"
	switch item.State {
	case RequirementStateReady:
		prefix = "• ✅"
	case RequirementStateAttention:
		prefix = "• ⚠️"
	case RequirementStateBlocked:
		prefix = "• ⛔"
	}
	if label == "" {
		return prefix + " " + detail
	}
	label = html.EscapeString(label)
	if detail == "" {
		return prefix + " " + label
	}
	return prefix + " <b>" + label + ":</b> " + detail
}

func renderBodySection(section BodySection) string {
	lines := collectLines(renderSectionTitle(section.Title), string(section.TextHTML))
	return strings.Join(lines, "\n\n")
}

func renderLabelValueSection(title string, items []labelValueItem) string {
	lines := make([]string, 0, len(items)+1)
	for _, item := range items {
		if line := renderLabelValueItem(item); line != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) == 0 {
		return ""
	}
	if title = renderSectionTitle(title); title != "" {
		lines = append([]string{title}, lines...)
	}
	return strings.Join(lines, "\n")
}

type labelValueItem struct {
	label string
	value string
}

func mapDetailItems(items []DetailItem) []labelValueItem {
	out := make([]labelValueItem, 0, len(items))
	for _, item := range items {
		out = append(out, labelValueItem{label: item.Label, value: string(item.ValueHTML)})
	}
	return out
}

func renderLabelValueItem(item labelValueItem) string {
	label := strings.TrimSpace(item.label)
	value := strings.TrimSpace(item.value)
	switch {
	case label == "" && value == "":
		return ""
	case label == "":
		return value
	case value == "":
		return "<b>" + html.EscapeString(label) + "</b>"
	default:
		return "<b>" + html.EscapeString(label) + "</b> " + value
	}
}

func renderActionMarkup(groups []ActionGroup, navigation []NavigationItem) *telego.InlineKeyboardMarkup {
	rows := make([][]telego.InlineKeyboardButton, 0)
	for _, group := range groups {
		row := make([]telego.InlineKeyboardButton, 0, len(group.Items))
		for _, item := range group.Items {
			if !item.Available {
				continue
			}
			if button, ok := renderActionButton(item); ok {
				row = append(row, button)
			}
		}
		if len(row) > 0 {
			rows = append(rows, row)
		}
	}
	for _, item := range navigation {
		label := strings.TrimSpace(item.Label)
		target := strings.TrimSpace(item.Target)
		if label == "" || target == "" {
			continue
		}
		rows = append(rows, tu.InlineKeyboardRow(BackButton(label, target)))
	}
	if len(rows) == 0 {
		return nil
	}
	return tu.InlineKeyboard(rows...)
}

func renderActionButton(item ActionItem) (telego.InlineKeyboardButton, bool) {
	label := strings.TrimSpace(item.Label)
	if label == "" {
		return telego.InlineKeyboardButton{}, false
	}
	var button telego.InlineKeyboardButton
	if item.Disabled {
		button = IconDisabledButton(label, item.IconEmojiID)
	} else {
		target := strings.TrimSpace(item.Target)
		if target == "" {
			return telego.InlineKeyboardButton{}, false
		}
		switch item.Kind {
		case ActionKindURL:
			button = IconURLButton(label, target, item.IconEmojiID)
		case ActionKindCopy:
			button = CopyTextButton(label, target)
		case ActionKindWebApp:
			button = WebAppButton(label, target)
		case ActionKindCallback:
			fallthrough
		default:
			button = IconCallbackButton(label, target, item.IconEmojiID)
		}
	}
	if style := strings.TrimSpace(item.Style); style != "" && style != StyleLink {
		button = button.WithStyle(style)
	}
	return button, true
}

func renderRichMessage(screen Screen) telego.InputRichMessage {
	if len(screen.RichBlocks) > 0 || len(screen.Documents) > 0 {
		return telego.InputRichMessage{Blocks: renderRichMessageBlocks(screen)}
	}
	return telego.InputRichMessage{HTML: renderRichMessageHTML(screen)}
}

func wrapRichParagraph(sectionHTML string) string {
	sectionHTML = strings.TrimSpace(sectionHTML)
	if sectionHTML == "" {
		return ""
	}
	return "<p>" + strings.ReplaceAll(sectionHTML, "\n", "<br>") + "</p>"
}

func renderRichMessageHTML(screen Screen) string {
	parts := make([]string, 0, len(screen.Body)+len(screen.Tables)+len(screen.Quotes)+len(screen.Actions)+4)
	if header := renderHeader(screen.Header); header != "" {
		parts = append(parts, wrapRichParagraph(header))
	}
	if reqs := renderRequirementsSection(screen.Requirements); reqs != "" {
		parts = append(parts, wrapRichParagraph(reqs))
	}
	if screen.DetailsAsTable {
		if detailsHTML := renderRichDetailsTable(screen.Details); detailsHTML != "" {
			parts = append(parts, detailsHTML)
		}
	} else if details := renderDetailsSection(screen.Details); details != "" {
		parts = append(parts, wrapRichParagraph(details))
	}
	for _, body := range screen.Body {
		if section := renderBodySection(body); section != "" {
			parts = append(parts, wrapRichParagraph(section))
		}
	}
	for _, table := range screen.Tables {
		if tableHTML := renderRichTable(table); tableHTML != "" {
			parts = append(parts, tableHTML)
		}
	}
	for _, quote := range screen.Quotes {
		if quoteHTML := renderExpandableQuote(quote); quoteHTML != "" {
			parts = append(parts, quoteHTML)
		}
	}
	if screen.InlineRichButtons {
		for _, group := range screen.Actions {
			if row := renderRichActionRow(group.Items, group.Align); row != "" {
				parts = append(parts, row)
			}
		}
		for _, item := range screen.Navigation {
			if row := renderRichActionRow([]ActionItem{{
				Kind:        ActionKindCallback,
				Label:       item.Label,
				Target:      item.Target,
				IconEmojiID: backButtonEmojiID,
				Available:   true,
			}}, AlignLeft); row != "" {
				parts = append(parts, row)
			}
		}
	}
	return strings.Join(parts, "\n")
}

func renderRichDetailsTable(details DetailsSection) string {
	rows := make([]string, 0, len(details.Items))
	for _, item := range details.Items {
		label := strings.TrimSuffix(strings.TrimSpace(item.Label), ":")
		value := strings.TrimSpace(string(item.ValueHTML))
		if label == "" && value == "" {
			continue
		}
		rows = append(rows, "<tr><th>"+html.EscapeString(label)+"</th><td>"+value+"</td></tr>")
	}
	if len(rows) == 0 {
		return ""
	}
	caption := ""
	if title := strings.TrimSpace(details.Title); title != "" {
		caption = "<caption>" + html.EscapeString(title) + "</caption>"
	}
	return "<table bordered striped compact>" + caption + strings.Join(rows, "") + "</table>"
}

func renderRichMessageBlocks(screen Screen) []telego.InputRichBlock {
	blocks := make([]telego.InputRichBlock, 0, len(screen.RichBlocks)+len(screen.Tables)+len(screen.Quotes)+len(screen.Documents)+4)
	if len(screen.RichBlocks) > 0 {
		blocks = append(blocks, screen.RichBlocks...)
	} else {
		if title := strings.TrimSpace(screen.Header.Title); title != "" {
			heading := title
			if emoji := strings.TrimSpace(screen.Header.Emoji); emoji != "" {
				heading = emoji + " " + heading
			}
			blocks = append(blocks, tu.RichBlockParagraph(tu.RichTextBold(tu.RichTextPlain(heading))))
		}
		if body := strings.TrimSpace(string(screen.Header.BodyHTML)); body != "" {
			blocks = append(blocks, tu.RichBlockParagraph(tu.RichTextPlain(html.UnescapeString(stripSimpleHTMLTags(body)))))
		}
		for _, body := range screen.Body {
			if text := strings.TrimSpace(string(body.TextHTML)); text != "" {
				blocks = append(blocks, tu.RichBlockParagraph(tu.RichTextPlain(html.UnescapeString(stripSimpleHTMLTags(text)))))
			}
		}
	}
	if screen.DetailsAsTable && len(screen.Details.Items) > 0 {
		rows := make([][]string, 0, len(screen.Details.Items))
		for _, item := range screen.Details.Items {
			label := strings.TrimSuffix(strings.TrimSpace(item.Label), ":")
			val := html.UnescapeString(stripSimpleHTMLTags(strings.TrimSpace(string(item.ValueHTML))))
			if label == "" && val == "" {
				continue
			}
			rows = append(rows, []string{label, val})
		}
		if len(rows) > 0 {
			if block := renderRichTableBlock(TableSection{
				Caption:  screen.Details.Title,
				Rows:     rows,
				Bordered: true,
				Striped:  true,
				Compact:  true,
			}); block != nil {
				blocks = append(blocks, block)
			}
		}
	}
	for _, table := range screen.Tables {
		if block := renderRichTableBlock(table); block != nil {
			blocks = append(blocks, block)
		}
	}
	for _, quote := range screen.Quotes {
		if block := renderExpandableQuoteBlock(quote); block != nil {
			blocks = append(blocks, block)
		}
	}
	for _, document := range screen.Documents {
		block := tu.RichBlockDocument(*tu.MediaDocument(document.File))
		if caption := strings.TrimSpace(document.Caption); caption != "" {
			block.Caption = tu.RichBlockCaption(tu.RichTextPlain(caption))
		}
		blocks = append(blocks, block)
	}
	if screen.InlineRichButtons {
		for _, group := range screen.Actions {
			if block := renderRichActionBlock(group.Items, group.Align); block != nil {
				blocks = append(blocks, block)
			}
		}
		for _, item := range screen.Navigation {
			if block := renderRichActionBlock([]ActionItem{{
				Kind:        ActionKindCallback,
				Label:       item.Label,
				Target:      item.Target,
				IconEmojiID: backButtonEmojiID,
				Available:   true,
			}}, AlignLeft); block != nil {
				blocks = append(blocks, block)
			}
		}
	}
	return blocks
}

func stripSimpleHTMLTags(s string) string {
	var b strings.Builder
	inTag := false
	for _, r := range s {
		switch {
		case r == '<':
			inTag = true
		case r == '>':
			inTag = false
		case !inTag:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func renderTableTextFallback(table TableSection) string {
	if len(table.Headers) == 0 && len(table.Rows) == 0 {
		return ""
	}
	lines := make([]string, 0, len(table.Rows)+2)
	if caption := strings.TrimSpace(table.Caption); caption != "" {
		lines = append(lines, "<b>"+html.EscapeString(caption)+"</b>")
	}
	for _, row := range table.Rows {
		if len(row) == 2 {
			lines = append(lines, "• <b>"+html.EscapeString(strings.TrimSpace(row[0]))+"</b> — "+html.EscapeString(strings.TrimSpace(row[1])))
		} else if len(row) > 0 {
			escaped := make([]string, 0, len(row))
			for _, cell := range row {
				escaped = append(escaped, html.EscapeString(strings.TrimSpace(cell)))
			}
			lines = append(lines, "• "+strings.Join(escaped, " — "))
		}
	}
	return strings.Join(lines, "\n")
}

func renderRichTable(table TableSection) string {
	if len(table.Headers) == 0 && len(table.Rows) == 0 {
		return ""
	}
	attrs := ""
	if table.Bordered {
		attrs += " bordered"
	}
	if table.Striped {
		attrs += " striped"
	}
	if table.Compact {
		attrs += " compact"
	}
	var body strings.Builder
	body.WriteString("<table" + attrs + ">")
	if caption := strings.TrimSpace(table.Caption); caption != "" {
		body.WriteString("<caption>" + html.EscapeString(caption) + "</caption>")
	}
	if len(table.Headers) > 0 {
		body.WriteString("<tr>")
		for _, header := range table.Headers {
			body.WriteString("<th>" + html.EscapeString(strings.TrimSpace(header)) + "</th>")
		}
		body.WriteString("</tr>")
	}
	for _, row := range table.Rows {
		body.WriteString("<tr>")
		for _, cell := range row {
			body.WriteString("<td>" + html.EscapeString(strings.TrimSpace(cell)) + "</td>")
		}
		body.WriteString("</tr>")
	}
	body.WriteString("</table>")
	return body.String()
}

func renderRichTableBlock(table TableSection) *telego.InputRichBlockTable {
	if len(table.Headers) == 0 && len(table.Rows) == 0 {
		return nil
	}
	rows := make([][]telego.RichBlockTableCell, 0, len(table.Rows)+1)
	if len(table.Headers) > 0 {
		header := make([]telego.RichBlockTableCell, 0, len(table.Headers))
		for _, value := range table.Headers {
			header = append(header, telego.RichBlockTableCell{Text: tu.RichTextPlain(strings.TrimSpace(value)), IsHeader: true})
		}
		rows = append(rows, header)
	}
	for _, values := range table.Rows {
		row := make([]telego.RichBlockTableCell, 0, len(values))
		for _, value := range values {
			row = append(row, tu.RichBlockTableCell(tu.RichTextPlain(strings.TrimSpace(value))))
		}
		rows = append(rows, row)
	}
	block := tu.RichBlockTable(rows...)
	block.IsBordered = table.Bordered
	block.IsStriped = table.Striped
	block.IsCompact = table.Compact
	if caption := strings.TrimSpace(table.Caption); caption != "" {
		block.Caption = tu.RichTextPlain(caption)
	}
	return block
}

func renderExpandableQuote(quote ExpandableQuote) string {
	text := strings.TrimSpace(quote.Text)
	if text == "" {
		return ""
	}
	content := html.EscapeString(text)
	if credit := strings.TrimSpace(quote.Credit); credit != "" {
		content += "<cite>" + html.EscapeString(credit) + "</cite>"
	}
	return "<blockquote expandable>" + content + "</blockquote>"
}

func renderExpandableQuoteBlock(quote ExpandableQuote) *telego.InputRichBlockExpandableBlockQuotation {
	text := strings.TrimSpace(quote.Text)
	if text == "" {
		return nil
	}
	block := tu.RichBlockExpandableBlockQuotation(tu.RichBlockParagraph(tu.RichTextPlain(text)))
	if credit := strings.TrimSpace(quote.Credit); credit != "" {
		block.Credit = tu.RichTextPlain(credit)
	}
	return block
}

func renderRichActionBlock(items []ActionItem, align string) *telego.InputRichBlockButtons {
	buttons := make([]telego.RichMessageButton, 0, len(items))
	for _, item := range items {
		if !item.Available {
			continue
		}
		if button, ok := renderRichMessageButton(item); ok {
			buttons = append(buttons, button)
		}
	}
	if len(buttons) == 0 {
		return nil
	}
	block := tu.RichBlockButtons(buttons...)
	switch strings.TrimSpace(align) {
	case AlignLeft, AlignCenter, AlignRight:
		block.Align = strings.TrimSpace(align)
	}
	return block
}

func renderRichMessageButton(item ActionItem) (telego.RichMessageButton, bool) {
	label := strings.TrimSpace(item.Label)
	target := strings.TrimSpace(item.Target)
	if label == "" || (target == "" && !item.Disabled) {
		return telego.RichMessageButton{}, false
	}
	text := telego.RichText(tu.RichTextPlain(label))
	if emojiID := strings.TrimSpace(item.IconEmojiID); emojiID != "" {
		text = tu.RichTextList(tu.RichTextCustomEmoji(emojiID, ""), tu.RichTextPlain(" "+label))
	}
	style := strings.TrimSpace(item.Style)
	if style == StyleLink && (item.Disabled || (item.Kind != "" && item.Kind != ActionKindCallback)) {
		style = ""
	}
	button := telego.RichMessageButton{Text: text, Style: style}
	switch {
	case item.Disabled:
		button.Disabled = &telego.DisabledButton{}
	case item.Kind == ActionKindURL:
		button.URL = target
	case item.Kind == ActionKindCopy:
		button.CopyText = &telego.CopyTextButton{Text: target}
	case item.Kind == ActionKindWebApp:
		button.WebApp = &telego.WebAppInfo{URL: target}
	default:
		button.CallbackData = target
	}
	return button, true
}

func renderRichActionRow(items []ActionItem, align string) string {
	buttons := make([]string, 0, len(items))
	for _, item := range items {
		if !item.Available {
			continue
		}
		if button := renderRichActionButton(item); button != "" {
			buttons = append(buttons, button)
		}
	}
	if len(buttons) == 0 {
		return ""
	}
	attrs := ""
	switch strings.TrimSpace(align) {
	case AlignLeft, AlignCenter, AlignRight:
		attrs = ` align="` + strings.TrimSpace(align) + `"`
	}
	return "<tg-button-row" + attrs + ">" + strings.Join(buttons, "") + "</tg-button-row>"
}

func renderRichActionButton(item ActionItem) string {
	label := strings.TrimSpace(item.Label)
	target := strings.TrimSpace(item.Target)
	if label == "" || (target == "" && !item.Disabled) {
		return ""
	}
	attrs := ""
	switch {
	case item.Disabled:
		attrs = ` type="disabled"`
	case item.Kind == ActionKindURL:
		attrs = ` type="url" url="` + html.EscapeString(target) + `"`
	case item.Kind == ActionKindCopy:
		attrs = ` type="copy_text" text="` + html.EscapeString(target) + `"`
	case item.Kind == ActionKindWebApp:
		attrs = ` type="web_app" url="` + html.EscapeString(target) + `"`
	default:
		attrs = ` type="callback_data" data="` + html.EscapeString(target) + `"`
	}
	style := strings.TrimSpace(item.Style)
	if style == StyleLink && (item.Disabled || (item.Kind != "" && item.Kind != ActionKindCallback)) {
		style = ""
	}
	if style != "" {
		attrs += ` style="` + html.EscapeString(style) + `"`
	}
	labelHTML := html.EscapeString(label)
	if emojiID := strings.TrimSpace(item.IconEmojiID); emojiID != "" {
		labelHTML = `<tg-emoji emoji-id="` + html.EscapeString(emojiID) + `"></tg-emoji> ` + labelHTML
	}
	return "<tg-button" + attrs + ">" + labelHTML + "</tg-button>"
}

func collectLines(lines ...string) []string {
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		out = append(out, line)
	}
	return out
}
