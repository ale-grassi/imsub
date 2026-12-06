package bot

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// telegramCallbackDataLimit is the Telegram Bot API hard limit for
// callback_data payloads, in bytes.
const telegramCallbackDataLimit = 64

func TestPreviewScenariosRenderAllLanguages(t *testing.T) {
	t.Parallel()

	scenarios := PreviewScenarios()
	if len(scenarios) == 0 {
		t.Fatal("PreviewScenarios() = empty, want scenarios")
	}

	seen := make(map[string]struct{}, len(scenarios))
	for _, scenario := range scenarios {
		if scenario.ID == "" {
			t.Fatalf("scenario = %+v, want non-empty ID", scenario)
		}
		if _, ok := seen[scenario.ID]; ok {
			t.Fatalf("duplicate scenario ID %q", scenario.ID)
		}
		seen[scenario.ID] = struct{}{}

		for _, lang := range []string{"en", "it"} {
			view := scenario.Render(lang)
			assertRenderedPreview(t, scenario.ID, lang, view)
		}
	}
}

func TestGalleryCoversAllViewBuilders(t *testing.T) {
	t.Parallel()

	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}

	// Internal composition helpers that are only invoked by other build*View builders.
	excluded := map[string]struct{}{
		"buildSubscriptionNoticeView":     {},
		"buildSubscriptionGraceStartView": {}, // Covered deterministically via buildSubscriptionGraceStartViewAt.
		"buildTextViewWithArgs":           {},
	}

	fset := token.NewFileSet()
	builders := make(map[string]struct{})
	calledInGallery := make(map[string]struct{})

	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Clean(name), nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil {
				continue
			}
			fnName := fn.Name.Name
			if strings.HasPrefix(fnName, "build") && strings.HasSuffix(fnName, "View") {
				if _, skip := excluded[fnName]; !skip {
					builders[fnName] = struct{}{}
				}
			}
		}
		if name == "gallery.go" {
			ast.Inspect(file, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				if id, ok := call.Fun.(*ast.Ident); ok {
					calledInGallery[id.Name] = struct{}{}
				}
				return true
			})
		}
	}

	if len(builders) == 0 {
		t.Fatal("found 0 build*View functions in bot package")
	}
	for builder := range builders {
		if _, ok := calledInGallery[builder]; !ok {
			t.Errorf("view builder %s is not exercised by any scenario in gallery.go", builder)
		}
	}
}

// assertRenderedPreview checks invariants that must hold for every message
// the bot can send: no fmt verb mismatches leaking from locale strings, no
// run-on blank lines, balanced HTML tags, and buttons Telegram will accept.
func assertRenderedPreview(t *testing.T, scenarioID, lang string, view PreviewView) {
	t.Helper()

	if view.Text == "" {
		t.Fatalf("scenario %q lang %q rendered empty text", scenarioID, lang)
	}
	if strings.Contains(view.Text, "%!") {
		t.Errorf("scenario %q lang %q text = %q, contains fmt error marker (locale verb/arg mismatch)", scenarioID, lang, view.Text)
	}
	if strings.Contains(view.Text, "\n\n\n") {
		t.Errorf("scenario %q lang %q text = %q, contains run-on blank lines", scenarioID, lang, view.Text)
	}
	for _, tag := range []string{"b", "i", "code", "a", "u", "s", "pre", "blockquote"} {
		open := strings.Count(view.Text, "<"+tag+">") + strings.Count(view.Text, "<"+tag+" ")
		closed := strings.Count(view.Text, "</"+tag+">")
		if open != closed {
			t.Errorf("scenario %q lang %q text = %q, unbalanced <%s> tags (%d open, %d closed)", scenarioID, lang, view.Text, tag, open, closed)
		}
	}
	if view.RichMessage != nil && view.RichMessage.HTML != "" {
		richHTML := view.RichMessage.HTML
		if strings.Contains(richHTML, "%!") {
			t.Errorf("scenario %q lang %q rich html = %q, contains fmt error marker", scenarioID, lang, richHTML)
		}
		for _, tag := range []string{"p", "table", "tr", "th", "td", "caption", "blockquote", "b", "i", "code", "a"} {
			open := strings.Count(richHTML, "<"+tag+">") + strings.Count(richHTML, "<"+tag+" ")
			closed := strings.Count(richHTML, "</"+tag+">")
			if open != closed {
				t.Errorf("scenario %q lang %q rich html = %q, unbalanced <%s> tags (%d open, %d closed)", scenarioID, lang, richHTML, tag, open, closed)
			}
		}
	}

	for rowIdx, row := range view.Buttons {
		if len(row) == 0 {
			t.Errorf("scenario %q lang %q button row %d is empty", scenarioID, lang, rowIdx)
		}
		for _, button := range row {
			if strings.TrimSpace(button.Label) == "" {
				t.Errorf("scenario %q lang %q button %+v has empty label", scenarioID, lang, button)
			}
			switch button.Kind {
			case PreviewButtonKindDisabled:
				if strings.TrimSpace(button.Target) != "" {
					t.Errorf("scenario %q lang %q disabled button %q has non-empty target %q, want empty", scenarioID, lang, button.Label, button.Target)
				}
			case "callback":
				if strings.TrimSpace(button.Target) == "" {
					t.Errorf("scenario %q lang %q button %q has empty target", scenarioID, lang, button.Label)
				}
				if len(button.Target) > telegramCallbackDataLimit {
					t.Errorf("scenario %q lang %q button %q callback data %q is %d bytes, exceeds Telegram limit %d", scenarioID, lang, button.Label, button.Target, len(button.Target), telegramCallbackDataLimit)
				}
			case "url", "copy", "webapp":
				if !strings.Contains(button.Target, "://") {
					t.Errorf("scenario %q lang %q button %q %s target = %q, want absolute URL", scenarioID, lang, button.Label, button.Kind, button.Target)
				}
			default:
				t.Errorf("scenario %q lang %q button %q has unknown kind %q", scenarioID, lang, button.Label, button.Kind)
			}
		}
	}
}
