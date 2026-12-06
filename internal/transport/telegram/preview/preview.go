package preview

import "html/template"

// TrustedTelegramHTML marks Telegram-formatted HTML produced by internal view
// builders as safe for template rendering.
func TrustedTelegramHTML(raw string) template.HTML {
	return template.HTML(raw) // #nosec G203 -- HTML is produced by trusted internal Telegram view builders.
}

// MessageCSS is the shared Telegram-inspired stylesheet used by both
// cmd/imsub-message-gallery and cmd/imsub-sandbox to render message bubbles,
// inline keyboards, button styles, and Bot API 10.x disabled/ephemeral states.
const MessageCSS = `
    strong {
      font-weight: 700;
    }
    code, kbd, pre, samp {
      font-family: Menlo,Monaco,Consolas,"Courier New",monospace;
    }
    code {
      padding: 2px 4px;
      font-size: 90%;
      color: #c7254e;
      background-color: #f9f2f4;
      border-radius: 4px;
    }
    pre {
      display: block;
      margin: 0;
      line-height: 1.42857143;
      word-break: break-all;
      word-wrap: break-word;
      color: #333;
      background-color: #f5f5f5;
      border-radius: 4px;
      overflow: auto;
      padding: 3px;
      border: 1px solid #eee;
      max-height: none;
      font-size: inherit;
    }
    .clearfix:after {
      content: " ";
      visibility: hidden;
      display: block;
      height: 0;
      clear: both;
    }
    .pull_left {
      float: left;
    }
    .pull_right {
      float: right;
    }
    .details {
      color: #70777b;
    }
    .message {
      margin: 0 -10px;
      transition: background-color 2s ease;
    }
    .service {
      padding: 10px 24px;
    }
    .service .body {
      text-align: center;
    }
    .message .userpic .initials {
      font-size: 16px;
    }
    .default {
      padding: 10px;
    }
    .default .from_name {
      color: #3892db;
      font-weight: 700;
      padding-bottom: 5px;
    }
    .default .body {
      margin-left: 60px;
    }
    .default .text {
      word-wrap: break-word;
      line-height: 150%;
      unicode-bidi: plaintext;
      text-align: start;
      white-space: pre-wrap;
    }
    .default .reply_to,
    .default .media_wrap {
      padding-bottom: 5px;
    }
    .userpic {
      display: block;
      border-radius: 50%;
      overflow: hidden;
    }
    .userpic .initials {
      display: block;
      color: #fff;
      text-align: center;
      text-transform: uppercase;
      user-select: none;
    }
    .userpic4 {
      background-color: #4f9cd9;
    }
    .bot_buttons_table {
      border-spacing: 0px 2px;
      width: 100%;
      margin-top: 6px;
    }
    .bot_buttons_table a {
      display: block;
      color: inherit;
      text-decoration: none;
    }
    .bot_buttons_table a:hover {
      text-decoration: none;
    }
    .bot_button_row {
      padding: 0;
    }
    .bot_button {
      border-radius: 8px;
      text-align: center;
      vertical-align: middle;
      background-color: #168acd40;
      padding: 0;
    }
    .bot_button.primary {
      background-color: #168acd55;
    }
    .bot_button.success {
      background-color: #64bf4755;
    }
    .bot_button.danger {
      background-color: #ff555540;
    }
    .bot_button.disabled {
      opacity: 0.55;
      cursor: default;
    }
    .bot_button_label {
      font-weight: 700;
      line-height: 1.3;
      word-break: break-word;
      padding: 8px 10px;
    }
    .bot_button_icon {
      display: inline-block;
      width: 10px;
      height: 10px;
      margin-right: 6px;
      border-radius: 3px;
      vertical-align: -1px;
      background: currentColor;
      opacity: 0.45;
    }
    .bot_button_empty {
      color: #70777b;
      font-style: italic;
      margin-top: 4px;
    }
    .ephemeral_badge {
      display: inline-block;
      margin-left: 6px;
      padding: 1px 6px;
      border-radius: 999px;
      font-size: 10px;
      font-weight: 600;
      color: #5c4b8a;
      background: #ece7fb;
    }
    .text p, .bubble_text p {
      margin: 0 0 8px;
    }
    .text p:last-child, .bubble_text p:last-child {
      margin-bottom: 0;
    }
    .text table, .bubble_text table {
      width: 100%;
      border-collapse: collapse;
      margin: 8px 0;
      font-size: 13px;
      white-space: normal;
    }
    .text table caption, .bubble_text table caption {
      text-align: left;
      font-weight: 700;
      margin-bottom: 4px;
      color: #4f6477;
    }
    .text table th, .text table td,
    .bubble_text table th, .bubble_text table td {
      padding: 5px 8px;
      text-align: left;
      border: 1px solid #d8e2ec;
    }
    .text table th, .bubble_text table th {
      font-weight: 600;
      color: #475b6d;
      background: #f5f8fb;
      width: 42%;
    }
    .text table[striped] tr:nth-child(even) td,
    .bubble_text table[striped] tr:nth-child(even) td {
      background: #fafcfe;
    }
    .text blockquote, .bubble_text blockquote {
      margin: 8px 0;
      padding: 6px 10px;
      border-left: 3px solid #3390ec;
      background: rgba(51, 144, 236, 0.08);
      border-radius: 4px;
      font-size: 13px;
      white-space: normal;
    }
`
