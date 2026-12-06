package client

import "strings"

type customEmojiReplacement struct {
	standard string
	customID string
}

var htmlCustomEmojiReplacer = strings.NewReplacer(customEmojiHTMLReplacements()...)

var htmlCustomEmojiReplacementTable = []customEmojiReplacement{
	{
		standard: "‼️⚠️",
		customID: "5420323339723881652",
	},
	{
		standard: "⏳",
		customID: "5386367538735104399",
	},
	{
		standard: "⚠️",
		customID: "5447644880824181073",
	},
	{
		standard: "✅",
		customID: "5206607081334906820",
	},
	{
		standard: "🎙️",
		customID: "5294339927318739359",
	},
	{
		standard: "⬇️",
		customID: "5406745015365943482",
	},
	{
		standard: "❗️",
		customID: "5274099962655816924",
	},
	{
		standard: "📩",
		customID: "5253742260054409879",
	},
	{
		standard: "😊",
		customID: "5461117441612462242",
	},
	{
		standard: "🔗",
		customID: "5271604874419647061",
	},
	{
		standard: "▶️",
		customID: "5348125953090403204",
	},
	{
		standard: "⏸️",
		customID: "5359543311897998264",
	},
	{
		standard: "🎉",
		customID: "5461151367559141950",
	},
	{
		standard: "🚫",
		customID: "5240241223632954241",
	},
	{
		standard: "❔",
		customID: "5452069934089641166",
	},
	{
		standard: "🗑️",
		customID: "5445267414562389170",
	},
	{
		standard: "⚙️",
		customID: "5341715473882955310",
	},
	{
		standard: "➡️",
		customID: "5416117059207572332",
	},
}

func customEmojiHTMLReplacements() []string {
	replacements := make([]string, 0, len(htmlCustomEmojiReplacementTable)*2)
	for _, replacement := range htmlCustomEmojiReplacementTable {
		if replacement.customID == "" {
			continue
		}
		replacements = append(
			replacements,
			replacement.standard,
			customEmojiTag(replacement.standard, replacement.customID),
		)
	}
	return replacements
}

func customEmojiTag(fallback, customEmojiID string) string {
	return `<tg-emoji emoji-id="` + customEmojiID + `">` + customEmojiFallback(fallback) + `</tg-emoji>`
}

func customEmojiFallback(fallback string) string {
	switch fallback {
	case "‼️⚠️":
		return "⚠️"
	default:
		return fallback
	}
}

func transformOutgoingText(text string, opts *MessageOptions) string {
	if text == "" || (opts != nil && (opts.DisableHTML || opts.DisableCustomEmoji)) {
		return text
	}

	// Apply global replacements first.
	text = htmlCustomEmojiReplacer.Replace(text)

	return text
}

// transformOutgoingRichHTML converts configured standard emoji into <tg-emoji>
// tags only within text runs outside HTML tags and outside existing <tg-emoji>
// elements, preventing corrupted attributes or nested <tg-emoji> tags.
func transformOutgoingRichHTML(raw string, opts *MessageOptions) string {
	if raw == "" || (opts != nil && (opts.DisableHTML || opts.DisableCustomEmoji)) {
		return raw
	}
	var out strings.Builder
	out.Grow(len(raw))
	inCustomEmoji := 0
	for i := 0; i < len(raw); {
		lt := strings.IndexByte(raw[i:], '<')
		if lt < 0 {
			segment := raw[i:]
			if inCustomEmoji == 0 {
				segment = htmlCustomEmojiReplacer.Replace(segment)
			}
			out.WriteString(segment)
			break
		}
		if lt > 0 {
			segment := raw[i : i+lt]
			if inCustomEmoji == 0 {
				segment = htmlCustomEmojiReplacer.Replace(segment)
			}
			out.WriteString(segment)
			i += lt
		}
		gt := strings.IndexByte(raw[i:], '>')
		if gt < 0 {
			out.WriteString(raw[i:])
			break
		}
		tag := raw[i : i+gt+1]
		lower := strings.ToLower(tag)
		switch {
		case strings.HasPrefix(lower, "<tg-emoji"):
			inCustomEmoji++
		case strings.HasPrefix(lower, "</tg-emoji") && inCustomEmoji > 0:
			inCustomEmoji--
		}
		out.WriteString(tag)
		i += gt + 1
	}
	return out.String()
}
