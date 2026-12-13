package bot

import (
	"strings"
	"testing"
	"time"

	"imsub/internal/core"
	"imsub/internal/platform/i18n"
	"imsub/internal/transport/telegram/ui"
)

func TestJoinNonEmptyLines(t *testing.T) {
	t.Parallel()
	if got := joinNonEmptyLines("a", "", "b"); got != "a\nb" {
		t.Fatalf("joinNonEmptyLines() = %q, want %q", got, "a\nb")
	}
}

func TestJoinNonEmptySections(t *testing.T) {
	t.Parallel()
	if got := joinNonEmptySections(textSection{text: "a"}, textSection{text: ""}, textSection{text: "b"}); got != "a\n\nb" {
		t.Fatalf("joinNonEmptySections() = %q, want %q", got, "a\n\nb")
	}
}

func TestRenderWarningBlock(t *testing.T) {
	t.Parallel()
	if got := renderWarningBlock("title", []string{"x", "y"}); got == "" {
		t.Fatal("renderWarningBlock() = empty, want text")
	}
}

func TestBuildMainMenuTextView(t *testing.T) {
	t.Parallel()
	view := buildMainMenuTextView("en", msgCmdHelp)
	if view.text == "" || view.opts.Markup == nil {
		t.Fatalf("buildMainMenuTextView() = %+v, want text and markup", view)
	}
}

func TestBuildInfoAndHelpViewsPrivacyPolicyLink(t *testing.T) {
	t.Parallel()

	withoutURL := buildInfoView("en", "")
	if withoutURL.opts.Markup == nil || len(withoutURL.opts.Markup.InlineKeyboard) != 1 || withoutURL.opts.Markup.InlineKeyboard[0][0].CallbackData != resetExportCallback() {
		t.Fatalf("buildInfoView(empty url) markup = %+v, want export data button only", withoutURL.opts.Markup)
	}
	invalidURL := buildInfoView("en", "javascript:alert(1)")
	if invalidURL.opts.Markup == nil || len(invalidURL.opts.Markup.InlineKeyboard) != 1 || invalidURL.opts.Markup.InlineKeyboard[0][0].CallbackData != resetExportCallback() {
		t.Fatalf("buildInfoView(non-http url) markup = %+v, want export data button only", invalidURL.opts.Markup)
	}
	withURL := buildInfoView("en", "https://example.com/privacy")
	if withURL.opts.Markup == nil || len(withURL.opts.Markup.InlineKeyboard) != 2 || withURL.opts.Markup.InlineKeyboard[0][0].CallbackData != resetExportCallback() || withURL.opts.Markup.InlineKeyboard[1][0].URL != "https://example.com/privacy" {
		t.Fatalf("buildInfoView(valid url) markup = %+v, want export data and privacy policy URL buttons", withURL.opts.Markup)
	}

	helpWithURL := buildHelpView("it", msgCmdHelp, "https://example.com/privacy")
	if helpWithURL.opts.Markup == nil {
		t.Fatal("buildHelpView(valid url) markup = nil, want buttons")
	}
	lastRow := helpWithURL.opts.Markup.InlineKeyboard[len(helpWithURL.opts.Markup.InlineKeyboard)-1]
	if len(lastRow) != 1 || lastRow[0].URL != "https://example.com/privacy" {
		t.Fatalf("buildHelpView(valid url) last row = %+v, want privacy policy URL button", lastRow)
	}
}

func TestBuildViewerErrorViewHasRefreshButton(t *testing.T) {
	t.Parallel()
	view := buildViewerErrorView("en")
	if view.text != i18n.Translate("en", msgViewerError) {
		t.Fatalf("buildViewerErrorView() text = %q, want %q", view.text, i18n.Translate("en", msgViewerError))
	}
	if !strings.Contains(view.text, "/start") {
		t.Fatalf("buildViewerErrorView() text = %q, want /start guidance", view.text)
	}
	if !strings.Contains(view.text, "/reset") {
		t.Fatalf("buildViewerErrorView() text = %q, want /reset guidance", view.text)
	}
	if view.opts.Markup == nil || len(view.opts.Markup.InlineKeyboard) != 1 || view.opts.Markup.InlineKeyboard[0][0].CallbackData != viewerRefreshCallback() {
		t.Fatalf("buildViewerErrorView() markup = %+v, want viewer refresh button", view.opts.Markup)
	}
}

func TestBuildCreatorErrorViewsHaveRetryButtons(t *testing.T) {
	t.Parallel()

	statusErr := buildCreatorStatusErrorView("en")
	if statusErr.opts.Markup == nil || statusErr.opts.Markup.InlineKeyboard[0][0].CallbackData != creatorRefreshCallback() {
		t.Fatalf("buildCreatorStatusErrorView() markup = %+v, want creator refresh button", statusErr.opts.Markup)
	}

	linkErr := buildCreatorLinkErrorView("en")
	if linkErr.text == "" {
		t.Fatalf("buildCreatorLinkErrorView() = %+v, want text", linkErr)
	}
	if !strings.Contains(linkErr.text, "/creator") {
		t.Fatalf("buildCreatorLinkErrorView() text = %q, want /creator guidance", linkErr.text)
	}
	if linkErr.opts.Markup == nil || linkErr.opts.Markup.InlineKeyboard[0][0].CallbackData != creatorRefreshCallback() {
		t.Fatalf("buildCreatorLinkErrorView() markup = %+v, want creator retry button", linkErr.opts.Markup)
	}
}

func TestBuildHelpViewRoleAwareActions(t *testing.T) {
	t.Parallel()

	creatorHelp := buildHelpView("en", msgCmdHelpCreator, "")
	if creatorHelp.opts.Markup == nil || creatorHelp.opts.Markup.InlineKeyboard[0][0].CallbackData != creatorMenuCallback() {
		t.Fatalf("creator help markup = %+v, want creator menu button first", creatorHelp.opts.Markup)
	}

	bothHelp := buildHelpView("en", msgCmdHelpBoth, "")
	if bothHelp.opts.Markup == nil || len(bothHelp.opts.Markup.InlineKeyboard[0]) != 2 ||
		bothHelp.opts.Markup.InlineKeyboard[0][0].CallbackData != viewerRefreshCallback() ||
		bothHelp.opts.Markup.InlineKeyboard[0][1].CallbackData != creatorMenuCallback() {
		t.Fatalf("both help markup = %+v, want viewer + creator buttons", bothHelp.opts.Markup)
	}

	unlinkedHelp := buildHelpView("en", msgCmdHelp, "")
	for _, row := range unlinkedHelp.opts.Markup.InlineKeyboard {
		for _, btn := range row {
			if btn.CallbackData == resetOpenCallback() {
				t.Fatalf("unlinked help should not offer Delete my data button: %+v", unlinkedHelp.opts.Markup)
			}
		}
	}
}

func TestBuildTextViewCreatorReconnectMismatchReturnsText(t *testing.T) {
	t.Parallel()
	view := buildTextView("en", msgCreatorReconnectMismatch)
	if view.text == "" {
		t.Fatalf("buildTextView() = %+v, want text", view)
	}
}

func TestBuildSubscriptionEndViewIncludesSubscribeMarkup(t *testing.T) {
	t.Parallel()
	view := buildSubscriptionEndView("en", "streamer1", []string{"VIP Lounge"})
	if view.text == "" || view.opts.Markup == nil || view.opts.RichMessage == nil {
		t.Fatalf("buildSubscriptionEndView() = %+v, want text, markup, and rich message", view)
	}
	if !strings.Contains(view.text, "VIP Lounge") {
		t.Fatalf("buildSubscriptionEndView() text = %q, want affected group name", view.text)
	}
}

func TestBuildSubscriptionEndViewEscapesBroadcasterLogin(t *testing.T) {
	t.Parallel()

	view := buildSubscriptionEndView("en", "<streamer>", []string{"<VIP>"})
	if !strings.Contains(view.text, "&lt;streamer&gt;") || !strings.Contains(view.text, "&lt;VIP&gt;") {
		t.Fatalf("buildSubscriptionEndView() text = %q, want escaped broadcaster login and group name", view.text)
	}
	if strings.Contains(view.text, "<streamer>") || strings.Contains(view.text, "<VIP>") {
		t.Fatalf("buildSubscriptionEndView() text = %q, did not expect raw values", view.text)
	}
}

func TestGraceRemainingHoursRoundsUp(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, time.March, 11, 10, 0, 0, 0, time.UTC)
	if got := graceRemainingHours(now.Add(72*time.Hour-time.Minute), now); got != 72 {
		t.Fatalf("graceRemainingHours() = %d, want 72", got)
	}
	if got := graceRemainingHours(now.Add(30*time.Minute), now); got != 1 {
		t.Fatalf("graceRemainingHours() = %d, want 1", got)
	}
	if got := graceRemainingHours(now, now); got != 0 {
		t.Fatalf("graceRemainingHours() = %d, want 0", got)
	}
}

func TestBuildSubscriptionStartViewIncludesJoinButtons(t *testing.T) {
	t.Parallel()

	view := buildSubscriptionStartView("en", core.UserIdentity{
		TwitchLogin:       "viewer_one",
		TwitchDisplayName: "Viewer One",
	}, "streamer1", core.JoinTargets{
		ActiveCreatorNames: []string{"streamer1"},
		JoinLinks: []core.JoinLink{{
			CreatorName: "streamer1",
			GroupName:   "VIP",
			InviteLink:  "https://t.me/+invite",
		}},
	})
	if view.text == "" || view.opts.Markup == nil || view.opts.RichMessage == nil {
		t.Fatalf("buildSubscriptionStartView() = %+v, want text, markup, and rich message", view)
	}
	if !strings.Contains(view.text, "New subscription active") {
		t.Fatalf("buildSubscriptionStartView() text = %q, want notification intro", view.text)
	}
	if !strings.Contains(view.text, "<code>Viewer One</code>") {
		t.Fatalf("buildSubscriptionStartView() text = %q, want viewer account", view.text)
	}
	if !strings.Contains(view.text, "Your subscription to <b>streamer1</b> is active.") {
		t.Fatalf("buildSubscriptionStartView() text = %q, want broadcaster-specific notice", view.text)
	}
	if strings.Contains(view.text, "Twitch connected") {
		t.Fatalf("buildSubscriptionStartView() text = %q, did not expect generic connected heading", view.text)
	}
	if !strings.Contains(view.text, "<b>Account:</b>") {
		t.Fatalf("buildSubscriptionStartView() text = %q, want account line under intro", view.text)
	}
	if !strings.Contains(view.text, "If a link expires, tap <b>Refresh</b> to load updated links") {
		t.Fatalf("buildSubscriptionStartView() text = %q, want linked status guidance", view.text)
	}
	if got, want := len(view.opts.Markup.InlineKeyboard), 3; got != want {
		t.Fatalf("buildSubscriptionStartView() rows = %d, want %d", got, want)
	}
	if got, want := view.opts.Markup.InlineKeyboard[1][0].CallbackData, viewerRefreshCallback(); got != want {
		t.Fatalf("buildSubscriptionStartView() refresh callback = %q, want %q", got, want)
	}
	if got, want := view.opts.Markup.InlineKeyboard[2][0].CallbackData, resetOpenCallback(); got != want {
		t.Fatalf("buildSubscriptionStartView() reset callback = %q, want %q", got, want)
	}
}

func TestBuildGroupBotRemovedOwnerViewEscapesGroupName(t *testing.T) {
	t.Parallel()

	view := buildGroupBotRemovedOwnerView("en", "<VIP>")
	if !strings.Contains(view.text, "&lt;VIP&gt;") {
		t.Fatalf("buildGroupBotRemovedOwnerView() text = %q, want escaped group name", view.text)
	}
	if strings.Contains(view.text, "<VIP>") {
		t.Fatalf("buildGroupBotRemovedOwnerView() text = %q, did not expect raw group name", view.text)
	}
	if view.opts.Markup == nil || len(view.opts.Markup.InlineKeyboard) != 1 || view.opts.Markup.InlineKeyboard[0][0].CallbackData != creatorLinkGroupOpenCallback() {
		t.Fatalf("buildGroupBotRemovedOwnerView() markup = %+v, want link-group button", view.opts.Markup)
	}
}

func TestBuildP2ActionableNotificationViews(t *testing.T) {
	t.Parallel()

	kickDM := buildGroupJoinNoticeUserKickDMView("en", -1001, "VIP", "imsub_bot", "0123456789abcdef")
	if kickDM.opts.Markup == nil || kickDM.opts.Markup.InlineKeyboard[0][0].URL != "https://t.me/imsub_bot?start=verify_-1001_0123456789abcdef" {
		t.Fatalf("kick DM markup = %+v, want signed verify_-1001 deep link", kickDM.opts.Markup)
	}

	compromisedDM := buildGroupCompromisedOwnerView("en", -1001, "VIP", "• Invite", "https://example.com/app/creator/")
	if compromisedDM.opts.Markup == nil || len(compromisedDM.opts.Markup.InlineKeyboard) != 2 {
		t.Fatalf("compromised owner DM markup = %+v, want 2 action rows", compromisedDM.opts.Markup)
	}
	if got := compromisedDM.opts.Markup.InlineKeyboard[0][0].CallbackData; got != creatorGroupPickCallback(-1001) {
		t.Fatalf("compromised owner DM button[0] = %q, want %q", got, creatorGroupPickCallback(-1001))
	}
	if got := compromisedDM.opts.Markup.InlineKeyboard[1][0].WebApp; got == nil || got.URL != "https://example.com/app/creator/?group=-1001" {
		t.Fatalf("compromised owner DM button[1] webApp = %+v, want group detail deep link", got)
	}

	subEnd := buildSubscriptionEndView("en", "streamer1", []string{"VIP"})
	if subEnd.opts.Markup == nil || len(subEnd.opts.Markup.InlineKeyboard) != 2 {
		t.Fatalf("subEnd markup = %+v, want Subscribe + Viewer dashboard rows", subEnd.opts.Markup)
	}
	if got := subEnd.opts.Markup.InlineKeyboard[1][0].CallbackData; got != viewerOpenCallback() {
		t.Fatalf("subEnd button[1] = %q, want %q", got, viewerOpenCallback())
	}

	unlinkedDM := buildCreatorUnlinkedCleanedUpView("en", "Alpha")
	if unlinkedDM.opts.Markup == nil || unlinkedDM.opts.Markup.InlineKeyboard[0][0].CallbackData != creatorMenuCallback() {
		t.Fatalf("unlinked cleanup DM markup = %+v, want creator:menu button", unlinkedDM.opts.Markup)
	}

	reconnCleanedDM := buildCreatorReconnectCleanedUpView("en", "Alpha", []string{"VIP"})
	if reconnCleanedDM.opts.Markup == nil || reconnCleanedDM.opts.Markup.InlineKeyboard[0][0].CallbackData != creatorMenuCallback() {
		t.Fatalf("reconnect cleanup DM markup = %+v, want creator:menu button", reconnCleanedDM.opts.Markup)
	}
}

func TestFormatAffectedGroupNamesSortsDedupsAndCaps(t *testing.T) {
	t.Parallel()

	got := formatAffectedGroupNames([]string{"Zeta", "Alpha", "Zeta", " ", "Delta", "Beta", "Gamma", "Epsilon", "Omega"})
	want := "Alpha, Beta, Delta, Epsilon, Gamma +2"
	if got != want {
		t.Fatalf("formatAffectedGroupNames() = %q, want %q", got, want)
	}
}

func TestBuildViewerVerifyNotSubscribedViewLongCreatorNameFallback(t *testing.T) {
	t.Parallel()

	longCreator := core.Creator{
		ID:                "c1",
		TwitchLogin:       "verylongstreamerlogin",
		TwitchDisplayName: "SuperDuperExtremelyLongStreamerName",
	}
	view := buildViewerVerifyNotSubscribedView("en", core.UserIdentity{TwitchLogin: "viewer"}, core.JoinTargets{}, longCreator, "", -1001, "0123456789abcdef")
	if view.opts.Markup == nil || len(view.opts.Markup.InlineKeyboard) < 2 {
		t.Fatalf("markup = %+v, want subscribe + check-again/wrong-account rows", view.opts.Markup)
	}
	if got := view.opts.Markup.InlineKeyboard[0][0].Text; got != "Subscribe on Twitch" {
		t.Fatalf("long creator subscribe button = %q, want fallback %q", got, "Subscribe on Twitch")
	}
	if got := view.opts.Markup.InlineKeyboard[1][1].Text; got != "Wrong account?" {
		t.Fatalf("second row button[1] = %q, want %q", got, "Wrong account?")
	}
}

func TestSharedScreenViewFromHTMLNormalizesHeader(t *testing.T) {
	t.Parallel()

	view := sharedScreenViewFromHTML(ui.TrustedHTML("✅ <b>Done</b>\nBody line"), nil, nil, false)
	if got, want := view.text, "✅ <b>Done</b>\n\nBody line"; got != want {
		t.Fatalf("sharedScreenViewFromHTML() text = %q, want header normalized to %q", got, want)
	}
}

func TestSharedScreenViewFromHTMLWithoutHeaderKeepsText(t *testing.T) {
	t.Parallel()

	const plain = "no header here, just <code>text</code>"
	view := sharedScreenViewFromHTML(ui.TrustedHTML(plain), nil, nil, true)
	if view.text != plain {
		t.Fatalf("sharedScreenViewFromHTML() text = %q, want unchanged %q", view.text, plain)
	}
	if !view.opts.DisablePreview {
		t.Fatal("sharedScreenViewFromHTML() DisablePreview = false, want true")
	}
}
