// Command imsub-docgen generates docs/reference.md from source code and checks for documentation drift.
package main

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"imsub/internal/app"
)

var (
	errReferenceOutOfDate = errors.New("docs/reference.md is out of date; regenerate with go run ./cmd/imsub-docgen")
	errRepoRootNotFound   = errors.New("could not locate repository root containing go.mod")
)

type referenceData struct {
	registeredCommands []registeredCommand
	advertisedCommands []advertisedCommand
	callbackDomains    []constEntry
	callbackVerbs      []constEntry
	creatorTargets     []constEntry
	resetOrigins       []constEntry
	resetScopes        []constEntry
	groupPolicies      []constEntry
	subEndGraces       []constEntry
	creatorAuthStates  []constEntry
	oauthModes         []constEntry
	kickReasons        []constEntry
	twitchScopes       []constEntry
	eventSubTypes      []constEntry
	eventSubStatuses   []constEntry
	schedules          []app.ScheduleSpec
	httpRoutes         []httpRoute
	redisKeys          []redisKeyEntry
	ttlConstants       []ttlEntry
}

type registeredCommand struct {
	Command string
	Scope   string
	Filter  string
	Handler string
}

type advertisedCommand struct {
	Command     string
	Description string
	Scope       string
	Language    string
	Ephemeral   bool
}

type constEntry struct {
	Name  string
	Value string
	Doc   string
}

type httpRoute struct {
	Route   string
	Handler string
	Limited bool
}

type redisKeyEntry struct {
	Helper  string
	Pattern string
}

type ttlEntry struct {
	Name   string
	Value  string
	Source string
	Doc    string
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "imsub-docgen: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("imsub-docgen", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)

	rootFlag := fs.String("root", "", "repository root (defaults to auto-detecting go.mod)")
	outFlag := fs.String("out", "docs/reference.md", "output path relative to root (or absolute)")
	checkFlag := fs.Bool("check", false, "exit non-zero if output file differs from generated content")

	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("parse flags: %w", err)
	}

	root := strings.TrimSpace(*rootFlag)
	if root == "" {
		var err error
		root, err = findRepoRoot()
		if err != nil {
			return err
		}
	}

	data, err := collectReferenceData(root)
	if err != nil {
		return err
	}
	rendered := renderReferenceMarkdown(data)

	outPath := *outFlag
	if !filepath.IsAbs(outPath) {
		outPath = filepath.Join(root, outPath)
	}
	outPath = filepath.Clean(outPath)

	if *checkFlag {
		existing, err := os.ReadFile(outPath) // #nosec G304 -- CLI explicitly reads the user-configured reference doc path.
		if err != nil {
			return fmt.Errorf("read existing reference doc: %w", err)
		}
		if !bytes.Equal(existing, rendered) {
			return errReferenceOutOfDate
		}
		return nil
	}

	if err := os.MkdirAll(filepath.Dir(outPath), 0o750); err != nil {
		return fmt.Errorf("create output dir: %w", err)
	}
	if err := os.WriteFile(outPath, rendered, 0o600); err != nil {
		return fmt.Errorf("write reference doc: %w", err)
	}
	fmt.Println(outPath)
	return nil
}

func findRepoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("getwd: %w", err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errRepoRootNotFound
		}
		dir = parent
	}
}

func parseGoFile(root, rel string) (*token.FileSet, *ast.File, error) {
	fset := token.NewFileSet()
	path := filepath.Join(root, rel)
	file, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
	if err != nil {
		return nil, nil, fmt.Errorf("parse %s: %w", rel, err)
	}
	return fset, file, nil
}

func collectReferenceData(root string) (referenceData, error) {
	var data referenceData

	botFSet, botFile, err := parseGoFile(root, "internal/transport/telegram/bot/bot.go")
	if err != nil {
		return data, err
	}
	data.registeredCommands = extractRegisteredCommands(botFSet, botFile)

	_, runFile, err := parseGoFile(root, "internal/app/run.go")
	if err != nil {
		return data, err
	}
	data.advertisedCommands = extractAdvertisedCommands(runFile)

	_, cbFile, err := parseGoFile(root, "internal/transport/telegram/bot/callbacks.go")
	if err != nil {
		return data, err
	}
	data.callbackDomains = extractTypedStringConsts(cbFile, "callbackDomain")
	data.callbackVerbs = extractTypedStringConsts(cbFile, "callbackVerb")
	data.resetOrigins = extractTypedStringConsts(cbFile, "resetOrigin")
	data.resetScopes = extractTypedStringConsts(cbFile, "resetScope")
	data.creatorTargets = extractPrefixedStringConsts(cbFile, "creatorCallbackTarget")

	_, typesFile, err := parseGoFile(root, "internal/core/types.go")
	if err != nil {
		return data, err
	}
	data.groupPolicies = extractTypedStringConsts(typesFile, "GroupPolicy")
	data.subEndGraces = extractTypedStringConsts(typesFile, "SubscriptionEndGrace")
	data.creatorAuthStates = extractTypedStringConsts(typesFile, "CreatorAuthStatus")
	data.oauthModes = extractTypedStringConsts(typesFile, "OAuthMode")

	_, kickFile, err := parseGoFile(root, "internal/core/kick_reason.go")
	if err != nil {
		return data, err
	}
	data.kickReasons = extractTypedStringConsts(kickFile, "KickReason")

	_, twitchFile, err := parseGoFile(root, "internal/core/twitch.go")
	if err != nil {
		return data, err
	}
	data.twitchScopes = extractPrefixedStringConsts(twitchFile, "Scope")
	data.eventSubTypes = extractPrefixedStringConsts(twitchFile, "EventType")
	data.eventSubStatuses = extractPrefixedStringConsts(twitchFile, "EventSubStatus")

	data.schedules = app.DefaultScheduleSpecs(app.DefaultBackupInterval)

	srvFSet, srvFile, err := parseGoFile(root, "internal/transport/http/server/server.go")
	if err != nil {
		return data, err
	}
	data.httpRoutes = extractHTTPRoutes(srvFSet, srvFile)

	_, redisFile, err := parseGoFile(root, "internal/adapter/redis/redis.go")
	if err != nil {
		return data, err
	}
	data.redisKeys = extractRedisKeys(redisFile)

	ttls, err := extractTTLs(root)
	if err != nil {
		return data, err
	}
	data.ttlConstants = ttls

	return data, nil
}

func extractRegisteredCommands(fset *token.FileSet, file *ast.File) []registeredCommand {
	var out []registeredCommand
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "HandleMessage" || len(call.Args) < 2 {
			return true
		}
		tracked, ok := call.Args[0].(*ast.CallExpr)
		if !ok {
			return true
		}
		ident, ok := tracked.Fun.(*ast.Ident)
		if !ok || ident.Name != "trackedCommand" || len(tracked.Args) != 3 {
			return true
		}
		cmd, ok1 := unquoteBasicLit(tracked.Args[0])
		scope, ok2 := unquoteBasicLit(tracked.Args[1])
		if !ok1 || !ok2 {
			return true
		}
		handler := exprString(fset, tracked.Args[2])
		predicate := exprString(fset, call.Args[1])
		filter := "any chat"
		switch {
		case strings.Contains(predicate, "privateOnly"):
			filter = "private only"
		case strings.Contains(predicate, "groupOnly"):
			filter = "group only"
		}
		out = append(out, registeredCommand{
			Command: "/" + cmd,
			Scope:   scope,
			Filter:  filter,
			Handler: handler,
		})
		return true
	})
	return out
}

func extractAdvertisedCommands(file *ast.File) []advertisedCommand {
	var out []advertisedCommand
	parseParamsLit := func(paramsLit *ast.CompositeLit) {
		scope := "default (all chats)"
		lang := "default (en)"
		var cmds []advertisedCommand
		for _, elt := range paramsLit.Elts {
			kv, ok := elt.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			key, ok := kv.Key.(*ast.Ident)
			if !ok {
				continue
			}
			switch key.Name {
			case "LanguageCode":
				if val, ok := unquoteBasicLit(kv.Value); ok && val != "" {
					lang = val
				}
			case "Scope":
				if scopeLit := unwrapCompositeLit(kv.Value); scopeLit != nil {
					if s, ok := scopeLit.Type.(*ast.SelectorExpr); ok {
						scope = s.Sel.Name
					}
				}
			case "Commands":
				cmdsLit, ok := kv.Value.(*ast.CompositeLit)
				if !ok {
					continue
				}
				for _, cmdElt := range cmdsLit.Elts {
					cmdLit, ok := cmdElt.(*ast.CompositeLit)
					if !ok {
						continue
					}
					var item advertisedCommand
					for _, field := range cmdLit.Elts {
						fkv, ok := field.(*ast.KeyValueExpr)
						if !ok {
							continue
						}
						fkey, ok := fkv.Key.(*ast.Ident)
						if !ok {
							continue
						}
						switch fkey.Name {
						case "Command":
							if v, ok := unquoteBasicLit(fkv.Value); ok {
								item.Command = "/" + v
							}
						case "Description":
							if v, ok := unquoteBasicLit(fkv.Value); ok {
								item.Description = v
							}
						case "IsEphemeral":
							if id, ok := fkv.Value.(*ast.Ident); ok && id.Name == "true" {
								item.Ephemeral = true
							}
						}
					}
					if item.Command != "" {
						cmds = append(cmds, item)
					}
				}
			}
		}
		for i := range cmds {
			cmds[i].Scope = scope
			cmds[i].Language = lang
			out = append(out, cmds[i])
		}
	}

	ast.Inspect(file, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		if sel, ok := lit.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "SetMyCommandsParams" {
			parseParamsLit(lit)
			return false
		}
		arr, ok := lit.Type.(*ast.ArrayType)
		if !ok {
			return true
		}
		eltType := arr.Elt
		if star, ok := eltType.(*ast.StarExpr); ok {
			eltType = star.X
		}
		if sel, ok := eltType.(*ast.SelectorExpr); ok && sel.Sel.Name == "SetMyCommandsParams" {
			for _, elt := range lit.Elts {
				if elemLit := unwrapCompositeLit(elt); elemLit != nil {
					parseParamsLit(elemLit)
				}
			}
			return false
		}
		return true
	})
	return out
}

func extractTypedStringConsts(file *ast.File, typeName string) []constEntry {
	var out []constEntry
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			ident, ok := vs.Type.(*ast.Ident)
			if !ok || ident.Name != typeName {
				continue
			}
			for i, name := range vs.Names {
				if i >= len(vs.Values) {
					continue
				}
				val, ok := unquoteBasicLit(vs.Values[i])
				if !ok {
					continue
				}
				out = append(out, constEntry{
					Name:  name.Name,
					Value: val,
					Doc:   firstDocLine(vs.Doc, vs.Comment),
				})
			}
		}
	}
	return out
}

func extractPrefixedStringConsts(file *ast.File, prefix string) []constEntry {
	var out []constEntry
	for _, decl := range file.Decls {
		gen, ok := decl.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			continue
		}
		for _, spec := range gen.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, name := range vs.Names {
				if !strings.HasPrefix(name.Name, prefix) || i >= len(vs.Values) {
					continue
				}
				val, ok := unquoteBasicLit(vs.Values[i])
				if !ok {
					continue
				}
				out = append(out, constEntry{
					Name:  name.Name,
					Value: val,
					Doc:   firstDocLine(vs.Doc, vs.Comment),
				})
			}
		}
	}
	return out
}

func extractHTTPRoutes(fset *token.FileSet, file *ast.File) []httpRoute {
	var out []httpRoute
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || (fn.Name.Name != "newMux" && fn.Name.Name != "registerWebAppRoutes") || fn.Body == nil {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || (sel.Sel.Name != "Handle" && sel.Sel.Name != "HandleFunc") || len(call.Args) != 2 {
				return true
			}
			route := formatRouteExpr(fset, call.Args[0])
			handlerExpr := exprString(fset, call.Args[1])
			limited := strings.Contains(handlerExpr, "RateLimit(") || strings.Contains(handlerExpr, "RateLimitJSON(")
			handler := summarizeHTTPHandler(handlerExpr)
			out = append(out, httpRoute{
				Route:   route,
				Handler: handler,
				Limited: limited,
			})
			return true
		})
	}
	return out
}

func formatRouteExpr(fset *token.FileSet, expr ast.Expr) string {
	if lit, ok := unquoteBasicLit(expr); ok {
		return lit
	}
	if bin, ok := expr.(*ast.BinaryExpr); ok && bin.Op == token.ADD {
		left := formatRouteExpr(fset, bin.X)
		right := formatRouteExpr(fset, bin.Y)
		return left + right
	}
	if id, ok := expr.(*ast.Ident); ok && id.Name == "base" {
		return "{WebAppPath}"
	}
	if sel, ok := expr.(*ast.SelectorExpr); ok {
		return "{" + sel.Sel.Name + "}"
	}
	return exprString(fset, expr)
}

func summarizeHTTPHandler(expr string) string {
	switch {
	case strings.Contains(expr, "WebAppPageRedirect"):
		return "WebAppPageRedirect"
	case strings.Contains(expr, "WebAppPage"):
		return "WebAppPage"
	case strings.Contains(expr, "WebAppAsset"):
		return "WebAppAsset"
	case strings.Contains(expr, "WebAppStatus"):
		return "WebAppStatus"
	case strings.Contains(expr, "WebAppOAuthStart"):
		return "WebAppOAuthStart"
	case strings.Contains(expr, "WebAppGroupHealth"):
		return "WebAppGroupHealth"
	case strings.Contains(expr, "WebAppGroupPolicy"):
		return "WebAppGroupPolicy"
	case strings.Contains(expr, "WebAppGroupLanguage"):
		return "WebAppGroupLanguage"
	case strings.Contains(expr, "WebAppGroupMemberTags"):
		return "WebAppGroupMemberTags"
	case strings.Contains(expr, "WebAppGroupJoinAlerts"):
		return "WebAppGroupJoinAlerts"
	case strings.Contains(expr, "WebAppGroupGrace"):
		return "WebAppGroupGrace"
	case strings.Contains(expr, "WebAppGroupUnregister"):
		return "WebAppGroupUnregister"
	case strings.Contains(expr, "WebAppGrace"):
		return "WebAppGrace"
	case strings.Contains(expr, "WebAppBlocklist"):
		return "WebAppBlocklist"
	case strings.Contains(expr, "OAuthStart"):
		return "OAuthStart"
	case strings.Contains(expr, "TwitchCallback"):
		return "TwitchCallback"
	case strings.Contains(expr, "EventSubWebhook"):
		return "EventSubWebhook"
	case strings.Contains(expr, "TelegramWebhook"):
		return "TelegramWebhook"
	case strings.Contains(expr, "Metrics.Handler"):
		return "Metrics.Handler"
	case strings.Contains(expr, "http.Redirect"):
		return "Redirect to repository homepage"
	case strings.Contains(expr, "deps.Store.Ping"):
		return "Readiness + Redis PING"
	default:
		return "Liveness check"
	}
}

func extractRedisKeys(file *ast.File) []redisKeyEntry {
	var out []redisKeyEntry
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || !strings.HasPrefix(fn.Name.Name, "key") || fn.Body == nil {
			continue
		}
		var pattern string
		for _, stmt := range fn.Body.List {
			ret, ok := stmt.(*ast.ReturnStmt)
			if !ok || len(ret.Results) != 1 {
				continue
			}
			pattern = formatRedisKeyExpr(ret.Results[0])
		}
		if pattern != "" {
			out = append(out, redisKeyEntry{
				Helper:  fn.Name.Name,
				Pattern: pattern,
			})
		}
	}
	slices.SortFunc(out, func(a, b redisKeyEntry) int {
		return strings.Compare(a.Pattern, b.Pattern)
	})
	return out
}

func formatRedisKeyExpr(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.BasicLit:
		if s, ok := unquoteBasicLit(e); ok {
			return s
		}
	case *ast.BinaryExpr:
		if e.Op == token.ADD {
			return formatRedisKeyExpr(e.X) + formatRedisKeyExpr(e.Y)
		}
	case *ast.Ident:
		return "{" + e.Name + "}"
	case *ast.CallExpr:
		if len(e.Args) > 0 {
			return formatRedisKeyExpr(e.Args[0])
		}
	}
	return "{...}"
}

func extractTTLs(root string) ([]ttlEntry, error) {
	specs := []struct {
		rel   string
		names []string
	}{
		{
			rel:   "internal/core/link_ttl.go",
			names: []string{"OAuthStateTTL", "ViewerInviteLinkTTL", "BootstrapInviteLinkTTL"},
		},
		{
			rel:   "internal/transport/http/handlers/eventsub_webhook.go",
			names: []string{"eventSubDedupTTL"},
		},
		{
			rel:   "internal/adapter/redis/readcache.go",
			names: []string{"readCacheTTL", "userIdentityCacheTTL", "memberTagsCacheTTL", "subscriberDigestTTL"},
		},
		{
			rel:   "internal/transport/telegram/bot/groups_membership.go",
			names: []string{"groupAdminsCacheTTL", "groupMsgDebounceTrackedTTL", "groupMsgDebounceUntrackedTTL", "groupMsgKickFailBackoff"},
		},
		{
			rel:   "internal/transport/telegram/bot/bot.go",
			names: []string{"dauThrottleWindow"},
		},
	}

	out := make([]ttlEntry, 0, 16)
	for _, spec := range specs {
		fset, file, err := parseGoFile(root, spec.rel)
		if err != nil {
			return nil, err
		}
		want := make(map[string]struct{}, len(spec.names))
		for _, name := range spec.names {
			want[name] = struct{}{}
		}
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.CONST {
				continue
			}
			for _, s := range gen.Specs {
				vs, ok := s.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for i, name := range vs.Names {
					if _, ok := want[name.Name]; !ok || i >= len(vs.Values) {
						continue
					}
					out = append(out, ttlEntry{
						Name:   name.Name,
						Value:  exprString(fset, vs.Values[i]),
						Source: spec.rel,
						Doc:    firstDocLine(vs.Doc, vs.Comment),
					})
				}
			}
		}
	}
	return out, nil
}

func unwrapCompositeLit(expr ast.Expr) *ast.CompositeLit {
	switch e := expr.(type) {
	case *ast.CompositeLit:
		return e
	case *ast.UnaryExpr:
		if cl, ok := e.X.(*ast.CompositeLit); ok {
			return cl
		}
	}
	return nil
}

func unquoteBasicLit(expr ast.Expr) (string, bool) {
	lit, ok := expr.(*ast.BasicLit)
	if !ok || lit.Kind != token.STRING {
		return "", false
	}
	val, err := strconv.Unquote(lit.Value)
	if err != nil {
		return "", false
	}
	return val, true
}

func exprString(fset *token.FileSet, expr ast.Expr) string {
	var buf bytes.Buffer
	if err := format.Node(&buf, fset, expr); err != nil {
		return ""
	}
	return strings.TrimSpace(buf.String())
}

func firstDocLine(groups ...*ast.CommentGroup) string {
	for _, g := range groups {
		if g == nil {
			continue
		}
		text := strings.TrimSpace(g.Text())
		if text == "" {
			continue
		}
		line := strings.ReplaceAll(text, "\n", " ")
		line = strings.Join(strings.Fields(line), " ")
		return line
	}
	return ""
}

func escapeMD(s string) string {
	return strings.ReplaceAll(s, "|", `\|`)
}

func renderReferenceMarkdown(data referenceData) []byte {
	var b bytes.Buffer
	b.WriteString("<!-- Code generated by cmd/imsub-docgen. DO NOT EDIT. -->\n\n")
	b.WriteString("# ImSub Reference\n\n")
	b.WriteString("Auto-generated from source code. Run `go run ./cmd/imsub-docgen` to regenerate.\n\n")
	b.WriteString("For interactive state diagrams and end-to-end sequences, see [docs/flows.md](flows.md).\n\n")

	b.WriteString("## Telegram Commands\n\n")
	b.WriteString("### Registered Handlers\n\n")
	b.WriteString("| Command | Telemetry Scope | Chat Filter | Handler |\n")
	b.WriteString("|---|---|---|---|\n")
	for _, cmd := range data.registeredCommands {
		fmt.Fprintf(&b, "| `%s` | `%s` | %s | `%s` |\n", cmd.Command, cmd.Scope, cmd.Filter, cmd.Handler)
	}
	b.WriteString("\n### Advertised via `SetMyCommands`\n\n")
	b.WriteString("| Command | Scope | Language | Ephemeral | Description |\n")
	b.WriteString("|---|---|---|---|---|\n")
	for _, cmd := range data.advertisedCommands {
		eph := "no"
		if cmd.Ephemeral {
			eph = "yes"
		}
		fmt.Fprintf(&b, "| `%s` | `%s` | `%s` | %s | %s |\n", cmd.Command, cmd.Scope, cmd.Language, eph, escapeMD(cmd.Description))
	}

	b.WriteString("\n## Callback Grammar\n\n")
	b.WriteString("Callbacks use colon-separated tokens: `<domain>:<verb>[:...]`.\n\n")
	writeConstTable(&b, "Domains", data.callbackDomains)
	writeConstTable(&b, "Verbs", data.callbackVerbs)
	writeConstTable(&b, "Creator Targets", data.creatorTargets)
	writeConstTable(&b, "Reset Scopes", data.resetScopes)

	b.WriteString("## Domain Enums\n\n")
	writeConstTable(&b, "Group Policies (`core.GroupPolicy`)", data.groupPolicies)
	writeConstTable(&b, "Subscription-End Grace (`core.SubscriptionEndGrace`)", data.subEndGraces)
	writeConstTable(&b, "Creator Auth Status (`core.CreatorAuthStatus`)", data.creatorAuthStates)
	writeConstTable(&b, "OAuth Modes (`core.OAuthMode`)", data.oauthModes)
	writeConstTable(&b, "Kick Reasons (`core.KickReason`)", data.kickReasons)

	b.WriteString("## Twitch Scopes & EventSub\n\n")
	writeConstTable(&b, "OAuth Scopes", data.twitchScopes)
	writeConstTable(&b, "EventSub Subscription Types", data.eventSubTypes)
	writeConstTable(&b, "EventSub Revocation Statuses", data.eventSubStatuses)

	b.WriteString("## Background Jobs\n\n")
	b.WriteString("| Job | Initial Delay | Interval | Timeout | Optional |\n")
	b.WriteString("|---|---|---|---|---|\n")
	for _, spec := range data.schedules {
		delay := "none"
		if spec.InitialDelay > 0 {
			delay = spec.InitialDelay.String() + " (±20%)"
		}
		opt := "no"
		if spec.Optional {
			opt = "yes"
		}
		fmt.Fprintf(&b, "| `%s` | %s | `%s` | `%s` | %s |\n", spec.Name, delay, spec.Interval, spec.Timeout, opt)
	}

	b.WriteString("\n## HTTP Routes\n\n")
	b.WriteString("| Route | Rate Limited | Handler |\n")
	b.WriteString("|---|---|---|\n")
	for _, route := range data.httpRoutes {
		rl := "no"
		if route.Limited {
			rl = "yes (public limiter)"
		}
		fmt.Fprintf(&b, "| `%s` | %s | %s |\n", route.Route, rl, escapeMD(route.Handler))
	}

	b.WriteString("\n## Redis Keys\n\n")
	b.WriteString("| Pattern | Helper |\n")
	b.WriteString("|---|---|\n")
	for _, key := range data.redisKeys {
		fmt.Fprintf(&b, "| `%s` | `%s` |\n", key.Pattern, key.Helper)
	}

	b.WriteString("\n## TTL & Throttle Constants\n\n")
	b.WriteString("| Constant | Value | Source | Notes |\n")
	b.WriteString("|---|---|---|---|\n")
	for _, ttl := range data.ttlConstants {
		fmt.Fprintf(&b, "| `%s` | `%s` | `%s` | %s |\n", ttl.Name, escapeMD(ttl.Value), ttl.Source, escapeMD(ttl.Doc))
	}

	return b.Bytes()
}

func writeConstTable(b *bytes.Buffer, heading string, entries []constEntry) {
	fmt.Fprintf(b, "### %s\n\n", heading)
	b.WriteString("| Constant | Value | Notes |\n")
	b.WriteString("|---|---|---|\n")
	for _, entry := range entries {
		fmt.Fprintf(b, "| `%s` | `%s` | %s |\n", entry.Name, entry.Value, escapeMD(entry.Doc))
	}
	b.WriteString("\n")
}
