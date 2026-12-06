package main

const htmlTemplates = `{{ define "page" }}<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>ImSub Telegram Message Gallery</title>
  <script type="text/javascript">
    function ShowTextCopied(content) {
      if (navigator.clipboard && navigator.clipboard.writeText) {
        navigator.clipboard.writeText(content);
      }
      return false;
    }
  </script>
  <style>
    body {
      margin: 0;
      font: 12px/18px 'Open Sans',"Lucida Grande","Lucida Sans Unicode",Arial,Helvetica,Verdana,sans-serif;
      background: #dfe6eb;
      color: #000;
    }
{{ messageCSS }}
    .page_wrap {
      background-color: #ffffff;
      color: #000000;
      min-height: 100vh;
    }
    .page_wrap a {
      color: #168acd;
      text-decoration: none;
    }
    .page_wrap a:hover {
      text-decoration: underline;
    }
    .page_body {
      padding-top: 8px;
      width: min(1720px, 100%);
      margin: 0 auto;
    }
    .gallery_intro {
      padding: 16px 24px 4px;
      color: #4b555a;
      font-size: 12px;
      line-height: 1.5;
    }
    .history {
      padding: 16px 0;
    }
    .section_grid {
      display: grid;
      grid-template-columns: repeat(auto-fit, 504px);
      gap: 12px;
      padding: 0 12px;
      align-items: start;
      justify-content: center;
    }
    .scenario_block {
      width: 504px;
      box-sizing: border-box;
      padding: 0 12px 12px;
    }
    .scenario_meta {
      display: inline-block;
      margin-top: 2px;
      font-family: Menlo,Monaco,Consolas,"Courier New",monospace;
      font-size: 11px;
      color: #5a6a72;
    }
    details.raw_toggle {
      margin-top: 8px;
      border: 1px solid #e3e6e8;
      border-radius: 6px;
      background: #fafbfc;
      overflow: hidden;
    }
    details.raw_toggle summary {
      cursor: pointer;
      padding: 6px 8px;
      color: #4f5d65;
      font-weight: 600;
      user-select: none;
    }
    details.raw_toggle pre {
      margin: 0;
      border: 0;
      border-top: 1px solid #e3e6e8;
      border-radius: 0;
      background: #f5f7f8;
      white-space: pre-wrap;
    }
    @media (max-width: 560px) {
      .page_body {
        width: 100%;
      }
      .section_grid {
        grid-template-columns: 1fr;
        padding: 0 4px;
      }
      .scenario_block {
        width: auto;
        padding: 0 4px 12px;
      }
    }
  </style>
</head>
<body>
  <div class="page_wrap">
    <div class="page_body chat_page">
      <div class="gallery_intro">
        Curated render of the Telegram bot&apos;s meaningful user-visible states. Generated at {{ .GeneratedAt }}.
        Language: {{ joinLangs .Languages }}.
      </div>
      <div class="history">
        {{ range .Sections }}{{ template "section" . }}{{ end }}
      </div>
    </div>
  </div>
</body>
</html>{{ end }}

{{ define "section" }}
<div class="message service">
  <div class="body details"><strong>{{ .Name }}</strong></div>
</div>
<div class="section_grid">
  {{ range .Scenarios }}{{ template "scenario_card" . }}{{ end }}
</div>
{{ end }}

{{ define "scenario_card" }}
<div class="scenario_block" id="{{ .ID }}">
  <div class="message service">
    <div class="body details">
      <strong>{{ .Title }}</strong><br>
      <span class="scenario_meta">{{ .ID }}</span>
      {{ if .Notes }}<br>{{ .Notes }}{{ end }}
    </div>
  </div>
  {{ range .Cards }}{{ template "message_card" . }}{{ end }}
</div>
{{ end }}

{{ define "message_card" }}
<div class="message default clearfix">
  <div class="pull_left userpic_wrap">
    <div class="userpic userpic4" style="width: 42px; height: 42px">
      <div class="initials" style="line-height: 42px">I</div>
    </div>
  </div>
  <div class="body">
    <div class="from_name">ImSub{{ if .HasRichMessage }} <span class="ephemeral_badge">Rich</span>{{ end }}</div>
    <div class="text">{{ renderHTML .DisplayHTML }}</div>
    {{ if .RichDocCaption }}<div class="bot_button_empty">Attachment: {{ .RichDocCaption }}</div>{{ end }}
    {{ if .HasButtons }}{{ template "button_table" .Buttons }}{{ else }}<div class="bot_button_empty">No inline keyboard</div>{{ end }}
    <details class="raw_toggle">
      <summary>Show raw Telegram HTML</summary>
      <pre>{{ .DisplayHTML }}</pre>
    </details>
  </div>
</div>
{{ end }}

{{ define "button_table" }}
<div class="media_wrap">
  <table class="bot_buttons_table">
    <tbody>
    {{ range . }}
      <tr>
        {{ range . }}
          <td class="bot_button_row">
            <div class="bot_button {{ .Style }}{{ if eq .Kind "disabled" }} disabled{{ end }}">
              <a href="" onclick="return ShowTextCopied({{ printf "Data: %s | Type: %s" .Target .Kind | printf "%q" }});">
                <div class="bot_button_label">{{ if .HasIcon }}<span class="bot_button_icon" aria-hidden="true"></span>{{ end }}{{ .Label }}</div>
              </a>
            </div>
          </td>
        {{ end }}
      </tr>
    {{ end }}
    </tbody>
  </table>
</div>
{{ end }}`
