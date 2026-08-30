package bot

import (
	"testing"

	"github.com/mymmrac/telego"
)

func TestBuildPrivacyExportViewEmbedsUploadedDocument(t *testing.T) {
	t.Parallel()

	view := buildPrivacyExportView("en", "imsub-export.json", []byte(`{"viewer":true}`))
	if view.text == "" || view.opts.RichMessage == nil {
		t.Fatalf("buildPrivacyExportView() = %+v, want fallback text and rich content", view)
	}
	blocks := view.opts.RichMessage.Blocks
	if len(blocks) != 2 {
		t.Fatalf("buildPrivacyExportView() blocks = %+v, want paragraph and document", blocks)
	}
	document, ok := blocks[1].(*telego.InputRichBlockDocument)
	if !ok {
		t.Fatalf("buildPrivacyExportView() block type = %T, want document", blocks[1])
	}
	if document.Caption == nil || document.Document.Type != telego.MediaTypeDocument {
		t.Fatalf("buildPrivacyExportView() document = %+v, want captioned uploaded document", document)
	}
}
