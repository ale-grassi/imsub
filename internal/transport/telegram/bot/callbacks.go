package bot

import (
	"strconv"
	"strings"

	"imsub/internal/core"
)

type callbackDomain string

const (
	callbackDomainViewer  callbackDomain = "viewer"
	callbackDomainCreator callbackDomain = "creator"
	callbackDomainGroup   callbackDomain = "group"
	callbackDomainReset   callbackDomain = "reset"
	callbackDomainReport  callbackDomain = "report"
)

type callbackVerb string

const (
	callbackVerbRefresh   callbackVerb = "refresh"
	callbackVerbReconnect callbackVerb = "reconnect"
	callbackVerbOpen      callbackVerb = "open"
	callbackVerbPick      callbackVerb = "pick"
	callbackVerbBack      callbackVerb = "back"
	callbackVerbMenu      callbackVerb = "menu"
	callbackVerbExecute   callbackVerb = "exec"
	callbackVerbExport    callbackVerb = "export"
	callbackVerbVerify    callbackVerb = "verify"
	callbackVerbCancel    callbackVerb = "cancel"
)

type resetScope string

const (
	resetScopeViewer   resetScope = "viewer"
	resetScopeCreator  resetScope = "creator"
	resetScopeBoth     resetScope = "both"
	resetScopeFeedback resetScope = "feedback"
)

const (
	creatorCallbackTargetGroups       = "groups"
	creatorCallbackTargetLinkGroup    = "link_group"
	creatorCallbackTargetLinkRetry    = "link_retry"
	creatorCallbackTargetGroup        = "group"
	creatorCallbackTargetGroupConfirm = "group_confirm"
	creatorCallbackTargetBlocklist    = "blocklist"
	creatorCallbackTargetGrace        = "grace"
	creatorCallbackTargetPolicy       = "policy"
	creatorCallbackTargetLanguage     = "language"
	creatorCallbackTargetMemberTags   = "member_tags"
	creatorCallbackTargetJoinAlerts   = "join_alerts"
	creatorCallbackTargetGroupGrace   = "group_grace"

	groupGraceInheritToken = "inherit"
)

type callbackAction struct {
	domain      callbackDomain
	verb        callbackVerb
	scope       resetScope
	target      string
	policy      core.GroupPolicy
	language    string
	grace       core.SubscriptionEndGrace
	toggle      string
	resetAction core.CreatorResetGroupAction
	chatID      int64
	threadID    int
}

type callbackRoute struct {
	domain callbackDomain
	verb   callbackVerb
	target string // empty if route has no fixed target token at index 2
	arity  int    // exact token count
	match  func(callbackAction) bool
	decode func(parts []string, a *callbackAction) bool
	encode func(a callbackAction) []string
}

var callbackRoutes = []callbackRoute{
	// Viewer
	{domain: callbackDomainViewer, verb: callbackVerbRefresh, arity: 2},
	{domain: callbackDomainViewer, verb: callbackVerbOpen, arity: 2},
	{
		domain: callbackDomainViewer,
		verb:   callbackVerbVerify,
		arity:  4,
		decode: decodeChatIDAndVerifySig,
		encode: encodeChatIDAndVerifySig,
	},

	// Creator dashboard & top-level flows
	{domain: callbackDomainCreator, verb: callbackVerbRefresh, arity: 2},
	{domain: callbackDomainCreator, verb: callbackVerbReconnect, arity: 2},
	{domain: callbackDomainCreator, verb: callbackVerbMenu, arity: 2},
	{domain: callbackDomainCreator, verb: callbackVerbOpen, target: creatorCallbackTargetGroups, arity: 3},
	{domain: callbackDomainCreator, verb: callbackVerbOpen, target: creatorCallbackTargetLinkGroup, arity: 3},
	{domain: callbackDomainCreator, verb: callbackVerbOpen, target: creatorCallbackTargetGrace, arity: 3},
	{domain: callbackDomainCreator, verb: callbackVerbBack, target: creatorCallbackTargetGroups, arity: 3},
	{domain: callbackDomainCreator, verb: callbackVerbExecute, target: creatorCallbackTargetBlocklist, arity: 3},
	{
		domain: callbackDomainCreator,
		verb:   callbackVerbExecute,
		target: creatorCallbackTargetGrace,
		arity:  4,
		decode: func(parts []string, a *callbackAction) bool {
			g := core.SubscriptionEndGrace(parts[3])
			if !validSubscriptionEndGrace(g) {
				return false
			}
			a.grace = g
			return true
		},
		encode: func(a callbackAction) []string { return []string{string(a.grace)} },
	},

	// Creator per-group navigation & linking
	{
		domain: callbackDomainCreator,
		verb:   callbackVerbOpen,
		target: creatorCallbackTargetLinkRetry,
		arity:  4,
		decode: decodeChatID3,
		encode: encodeChatID,
	},
	{
		domain: callbackDomainCreator,
		verb:   callbackVerbOpen,
		target: creatorCallbackTargetGroupConfirm,
		arity:  4,
		decode: decodeChatID3,
		encode: encodeChatID,
	},
	{
		domain: callbackDomainCreator,
		verb:   callbackVerbOpen,
		target: creatorCallbackTargetPolicy,
		arity:  4,
		decode: decodeChatID3,
		encode: encodeChatID,
	},
	{
		domain: callbackDomainCreator,
		verb:   callbackVerbOpen,
		target: creatorCallbackTargetLanguage,
		arity:  4,
		decode: decodeChatID3,
		encode: encodeChatID,
	},
	{
		domain: callbackDomainCreator,
		verb:   callbackVerbOpen,
		target: creatorCallbackTargetGroupGrace,
		arity:  4,
		decode: decodeChatID3,
		encode: encodeChatID,
	},
	{
		domain: callbackDomainCreator,
		verb:   callbackVerbPick,
		target: creatorCallbackTargetGroup,
		arity:  4,
		decode: decodeChatID3,
		encode: encodeChatID,
	},
	{
		domain: callbackDomainCreator,
		verb:   callbackVerbPick,
		target: creatorCallbackTargetPolicy,
		arity:  5,
		decode: decodePolicyAndChatID(3, 4),
		encode: encodePolicyAndChatID,
	},
	{
		domain: callbackDomainCreator,
		verb:   callbackVerbExecute,
		target: creatorCallbackTargetLinkGroup,
		arity:  5,
		decode: decodePolicyAndChatID(3, 4),
		encode: encodePolicyAndChatID,
	},
	{
		domain: callbackDomainCreator,
		verb:   callbackVerbExecute,
		target: creatorCallbackTargetPolicy,
		arity:  5,
		decode: decodePolicyAndChatID(3, 4),
		encode: encodePolicyAndChatID,
	},
	{
		domain: callbackDomainCreator,
		verb:   callbackVerbExecute,
		target: creatorCallbackTargetLanguage,
		arity:  5,
		decode: func(parts []string, a *callbackAction) bool {
			raw := strings.ToLower(strings.TrimSpace(parts[3]))
			if !validGroupLanguage(raw) {
				return false
			}
			chatID, ok := parseNonZeroInt64(parts[4])
			if !ok {
				return false
			}
			a.language = raw
			a.chatID = chatID
			return true
		},
		encode: func(a callbackAction) []string { return []string{a.language, strconv.FormatInt(a.chatID, 10)} },
	},
	{
		domain: callbackDomainCreator,
		verb:   callbackVerbExecute,
		target: creatorCallbackTargetGroupGrace,
		arity:  5,
		decode: func(parts []string, a *callbackAction) bool {
			raw := parts[3]
			if !validGroupGraceToggle(raw) {
				return false
			}
			chatID, ok := parseNonZeroInt64(parts[4])
			if !ok {
				return false
			}
			a.toggle = raw
			a.chatID = chatID
			return true
		},
		encode: func(a callbackAction) []string { return []string{a.toggle, strconv.FormatInt(a.chatID, 10)} },
	},
	{
		domain: callbackDomainCreator,
		verb:   callbackVerbExecute,
		target: creatorCallbackTargetMemberTags,
		arity:  5,
		decode: decodeOnOffToggleAndChatID,
		encode: encodeToggleAndChatID,
	},
	{
		domain: callbackDomainCreator,
		verb:   callbackVerbExecute,
		target: creatorCallbackTargetJoinAlerts,
		arity:  5,
		decode: decodeOnOffToggleAndChatID,
		encode: encodeToggleAndChatID,
	},
	{
		domain: callbackDomainCreator,
		verb:   callbackVerbExecute,
		target: creatorCallbackTargetGroup,
		arity:  5,
		decode: func(parts []string, a *callbackAction) bool {
			act := core.CreatorResetGroupAction(parts[3])
			if !validResetAction(act) {
				return false
			}
			chatID, ok := parseNonZeroInt64(parts[4])
			if !ok {
				return false
			}
			a.resetAction = act
			a.chatID = chatID
			return true
		},
		encode: func(a callbackAction) []string {
			return []string{string(a.resetAction), strconv.FormatInt(a.chatID, 10)}
		},
	},

	// Group in-chat fallback /linkgroup policy pick (with optional forum thread ID)
	{
		domain: callbackDomainGroup,
		verb:   callbackVerbPick,
		arity:  4,
		match:  func(a callbackAction) bool { return a.threadID == 0 },
		decode: decodePolicyAndChatID(2, 3),
		encode: encodePolicyAndChatID,
	},
	{
		domain: callbackDomainGroup,
		verb:   callbackVerbPick,
		arity:  5,
		match:  func(a callbackAction) bool { return a.threadID > 0 },
		decode: func(parts []string, a *callbackAction) bool {
			if !decodePolicyAndChatID(2, 3)(parts, a) {
				return false
			}
			threadID, err := strconv.Atoi(parts[4])
			if err != nil || threadID <= 0 {
				return false
			}
			a.threadID = threadID
			return true
		},
		encode: func(a callbackAction) []string {
			return []string{string(a.policy), strconv.FormatInt(a.chatID, 10), strconv.Itoa(a.threadID)}
		},
	},

	// Reset (2-step, origin-free) & GDPR data export
	{domain: callbackDomainReset, verb: callbackVerbOpen, arity: 2},
	{
		// Decode-only compatibility alias for pre-deploy messages carrying
		// reset:open:<origin> buttons.
		domain: callbackDomainReset,
		verb:   callbackVerbOpen,
		arity:  3,
		match:  func(callbackAction) bool { return false },
		decode: func(parts []string, _ *callbackAction) bool {
			return parts[2] == "viewer" || parts[2] == "creator" || parts[2] == "reset"
		},
	},
	{domain: callbackDomainReset, verb: callbackVerbBack, arity: 2},
	{domain: callbackDomainReset, verb: callbackVerbMenu, arity: 2},
	{domain: callbackDomainReset, verb: callbackVerbExport, arity: 2},
	{
		domain: callbackDomainReset,
		verb:   callbackVerbPick,
		arity:  3,
		decode: decodeResetScopeAt(2),
		encode: func(a callbackAction) []string { return []string{string(a.scope)} },
	},
	{
		domain: callbackDomainReset,
		verb:   callbackVerbExecute,
		arity:  3,
		match:  func(a callbackAction) bool { return a.resetAction == "" },
		decode: decodeResetScopeAt(2),
		encode: func(a callbackAction) []string { return []string{string(a.scope)} },
	},
	{
		domain: callbackDomainReset,
		verb:   callbackVerbExecute,
		arity:  4,
		match:  func(a callbackAction) bool { return a.resetAction != "" },
		decode: func(parts []string, a *callbackAction) bool {
			if !decodeResetScopeAt(2)(parts, a) || a.scope == resetScopeFeedback {
				return false
			}
			act := core.CreatorResetGroupAction(parts[3])
			if !validResetAction(act) {
				return false
			}
			a.resetAction = act
			return true
		},
		encode: func(a callbackAction) []string { return []string{string(a.scope), string(a.resetAction)} },
	},

	// Report feedback flow
	{domain: callbackDomainReport, verb: callbackVerbOpen, arity: 2},
	{domain: callbackDomainReport, verb: callbackVerbCancel, arity: 2},
}

func (a callbackAction) String() string {
	for _, route := range callbackRoutes {
		if route.domain != a.domain || route.verb != a.verb || route.target != a.target {
			continue
		}
		if route.match != nil && !route.match(a) {
			continue
		}
		parts := []string{string(a.domain), string(a.verb)}
		if route.target != "" {
			parts = append(parts, route.target)
		}
		if route.encode != nil {
			parts = append(parts, route.encode(a)...)
		}
		return strings.Join(parts, ":")
	}
	return ""
}

func parseCallbackAction(data string) (callbackAction, bool) {
	parts := strings.Split(data, ":")
	if len(parts) < 2 {
		return callbackAction{}, false
	}
	domain := callbackDomain(parts[0])
	verb := callbackVerb(parts[1])
	for _, route := range callbackRoutes {
		if route.domain != domain || route.verb != verb || len(parts) != route.arity {
			continue
		}
		if route.target != "" && (len(parts) < 3 || parts[2] != route.target) {
			continue
		}
		action := callbackAction{
			domain: domain,
			verb:   verb,
			target: route.target,
		}
		if route.decode != nil && !route.decode(parts, &action) {
			return callbackAction{}, false
		}
		return action, true
	}
	return callbackAction{}, false
}

func parseNonZeroInt64(raw string) (int64, bool) {
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || v == 0 {
		return 0, false
	}
	return v, true
}

func decodeChatIDAndVerifySig(parts []string, a *callbackAction) bool {
	chatID, ok := parseNonZeroInt64(parts[2])
	if !ok || !validVerifySigHex(parts[3]) {
		return false
	}
	a.chatID = chatID
	a.toggle = parts[3]
	return true
}

func encodeChatIDAndVerifySig(a callbackAction) []string {
	return []string{strconv.FormatInt(a.chatID, 10), a.toggle}
}

func validVerifySigHex(sig string) bool {
	if len(sig) != 16 {
		return false
	}
	for i := range len(sig) {
		c := sig[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func decodeChatID3(parts []string, a *callbackAction) bool {
	chatID, ok := parseNonZeroInt64(parts[3])
	if !ok {
		return false
	}
	a.chatID = chatID
	return true
}

func encodeChatID(a callbackAction) []string {
	return []string{strconv.FormatInt(a.chatID, 10)}
}

func decodePolicyAndChatID(policyIdx, chatIdx int) func([]string, *callbackAction) bool {
	return func(parts []string, a *callbackAction) bool {
		policy := core.GroupPolicy(parts[policyIdx])
		if !validGroupPolicy(policy) {
			return false
		}
		chatID, ok := parseNonZeroInt64(parts[chatIdx])
		if !ok {
			return false
		}
		a.policy = policy
		a.chatID = chatID
		return true
	}
}

func encodePolicyAndChatID(a callbackAction) []string {
	return []string{string(a.policy), strconv.FormatInt(a.chatID, 10)}
}

func decodeOnOffToggleAndChatID(parts []string, a *callbackAction) bool {
	if !validOnOffToggle(parts[3]) {
		return false
	}
	chatID, ok := parseNonZeroInt64(parts[4])
	if !ok {
		return false
	}
	a.toggle = parts[3]
	a.chatID = chatID
	return true
}

func encodeToggleAndChatID(a callbackAction) []string {
	return []string{a.toggle, strconv.FormatInt(a.chatID, 10)}
}

func decodeResetScopeAt(idx int) func([]string, *callbackAction) bool {
	return func(parts []string, a *callbackAction) bool {
		scope := resetScope(parts[idx])
		if !scope.valid() {
			return false
		}
		a.scope = scope
		return true
	}
}

func (s resetScope) valid() bool {
	switch s {
	case resetScopeViewer, resetScopeCreator, resetScopeBoth, resetScopeFeedback:
		return true
	default:
		return false
	}
}

func validResetAction(a core.CreatorResetGroupAction) bool {
	switch a {
	case core.CreatorResetKeepMembers, core.CreatorResetKickTrackedMembers:
		return true
	default:
		return false
	}
}

func validGroupPolicy(p core.GroupPolicy) bool {
	switch p {
	case core.GroupPolicyObserve, core.GroupPolicyObserveWarn, core.GroupPolicyKick, core.GroupPolicyGraceWeek:
		return true
	default:
		return false
	}
}

func validSubscriptionEndGrace(g core.SubscriptionEndGrace) bool {
	switch g {
	case core.SubscriptionEndGraceOff, core.SubscriptionEndGrace24h, core.SubscriptionEndGrace48h, core.SubscriptionEndGrace72h:
		return true
	default:
		return false
	}
}

func validGroupLanguage(lang string) bool {
	switch lang {
	case "en", "it":
		return true
	default:
		return false
	}
}

func validOnOffToggle(toggle string) bool {
	return toggle == "on" || toggle == "off"
}

func validGroupGraceToggle(toggle string) bool {
	if toggle == groupGraceInheritToken {
		return true
	}
	return validSubscriptionEndGrace(core.SubscriptionEndGrace(toggle))
}

func viewerRefreshCallback() string {
	return callbackAction{domain: callbackDomainViewer, verb: callbackVerbRefresh}.String()
}

func viewerOpenCallback() string {
	return callbackAction{domain: callbackDomainViewer, verb: callbackVerbOpen}.String()
}

func viewerVerifyCallback(chatID int64, sig string) string {
	return callbackAction{domain: callbackDomainViewer, verb: callbackVerbVerify, chatID: chatID, toggle: sig}.String()
}

func creatorRefreshCallback() string {
	return callbackAction{domain: callbackDomainCreator, verb: callbackVerbRefresh}.String()
}

func creatorReconnectCallback() string {
	return callbackAction{domain: callbackDomainCreator, verb: callbackVerbReconnect}.String()
}

func creatorManageGroupsCallback() string {
	return callbackAction{domain: callbackDomainCreator, verb: callbackVerbOpen, target: creatorCallbackTargetGroups}.String()
}

func creatorLinkGroupOpenCallback() string {
	return callbackAction{domain: callbackDomainCreator, verb: callbackVerbOpen, target: creatorCallbackTargetLinkGroup}.String()
}

func creatorLinkGroupRetryCallback(chatID int64) string {
	return callbackAction{domain: callbackDomainCreator, verb: callbackVerbOpen, target: creatorCallbackTargetLinkRetry, chatID: chatID}.String()
}

func creatorLinkGroupExecuteCallback(chatID int64, policy core.GroupPolicy) string {
	return callbackAction{domain: callbackDomainCreator, verb: callbackVerbExecute, target: creatorCallbackTargetLinkGroup, policy: policy, chatID: chatID}.String()
}

func creatorGraceOpenCallback() string {
	return callbackAction{domain: callbackDomainCreator, verb: callbackVerbOpen, target: creatorCallbackTargetGrace}.String()
}

func creatorGroupPickCallback(chatID int64) string {
	return callbackAction{domain: callbackDomainCreator, verb: callbackVerbPick, target: creatorCallbackTargetGroup, chatID: chatID}.String()
}

func creatorGroupPolicyOpenCallback(chatID int64) string {
	return callbackAction{domain: callbackDomainCreator, verb: callbackVerbOpen, target: creatorCallbackTargetPolicy, chatID: chatID}.String()
}

func creatorGroupLanguageOpenCallback(chatID int64) string {
	return callbackAction{domain: callbackDomainCreator, verb: callbackVerbOpen, target: creatorCallbackTargetLanguage, chatID: chatID}.String()
}

func creatorGroupGraceOpenCallback(chatID int64) string {
	return callbackAction{domain: callbackDomainCreator, verb: callbackVerbOpen, target: creatorCallbackTargetGroupGrace, chatID: chatID}.String()
}

func creatorGroupGraceExecuteCallback(chatID int64, toggle string) string {
	return callbackAction{domain: callbackDomainCreator, verb: callbackVerbExecute, target: creatorCallbackTargetGroupGrace, toggle: toggle, chatID: chatID}.String()
}

func creatorGroupConfirmCallback(chatID int64) string {
	return callbackAction{domain: callbackDomainCreator, verb: callbackVerbOpen, target: creatorCallbackTargetGroupConfirm, chatID: chatID}.String()
}

func creatorGroupPolicyPickCallback(chatID int64, policy core.GroupPolicy) string {
	return callbackAction{domain: callbackDomainCreator, verb: callbackVerbPick, target: creatorCallbackTargetPolicy, policy: policy, chatID: chatID}.String()
}

func creatorGroupPolicyExecuteCallback(chatID int64, policy core.GroupPolicy) string {
	return callbackAction{domain: callbackDomainCreator, verb: callbackVerbExecute, target: creatorCallbackTargetPolicy, policy: policy, chatID: chatID}.String()
}

func creatorGroupLanguageExecuteCallback(chatID int64, language string) string {
	return callbackAction{domain: callbackDomainCreator, verb: callbackVerbExecute, target: creatorCallbackTargetLanguage, language: language, chatID: chatID}.String()
}

func creatorGroupBackCallback() string {
	return callbackAction{domain: callbackDomainCreator, verb: callbackVerbBack, target: creatorCallbackTargetGroups}.String()
}

func creatorMenuCallback() string {
	return callbackAction{domain: callbackDomainCreator, verb: callbackVerbMenu}.String()
}

func creatorGroupExecuteWithActionCallback(chatID int64, action core.CreatorResetGroupAction) string {
	return callbackAction{domain: callbackDomainCreator, verb: callbackVerbExecute, target: creatorCallbackTargetGroup, resetAction: action, chatID: chatID}.String()
}

func creatorBlocklistToggleCallback() string {
	return callbackAction{domain: callbackDomainCreator, verb: callbackVerbExecute, target: creatorCallbackTargetBlocklist}.String()
}

func creatorGraceExecuteCallback(grace core.SubscriptionEndGrace) string {
	return callbackAction{domain: callbackDomainCreator, verb: callbackVerbExecute, target: creatorCallbackTargetGrace, grace: grace}.String()
}

func creatorGroupMemberTagsExecuteCallback(chatID int64, toggle string) string {
	return callbackAction{domain: callbackDomainCreator, verb: callbackVerbExecute, target: creatorCallbackTargetMemberTags, toggle: toggle, chatID: chatID}.String()
}

func creatorGroupJoinAlertsExecuteCallback(chatID int64, toggle string) string {
	return callbackAction{domain: callbackDomainCreator, verb: callbackVerbExecute, target: creatorCallbackTargetJoinAlerts, toggle: toggle, chatID: chatID}.String()
}

func groupRegisterPolicyCallback(chatID int64, threadID int, policy core.GroupPolicy) string {
	return callbackAction{domain: callbackDomainGroup, verb: callbackVerbPick, policy: policy, chatID: chatID, threadID: threadID}.String()
}

func resetOpenCallback() string {
	return callbackAction{domain: callbackDomainReset, verb: callbackVerbOpen}.String()
}

func resetPickCallback(scope resetScope) string {
	return callbackAction{domain: callbackDomainReset, verb: callbackVerbPick, scope: scope}.String()
}

func resetBackCallback() string {
	return callbackAction{domain: callbackDomainReset, verb: callbackVerbBack}.String()
}

func resetMenuCallback() string {
	return callbackAction{domain: callbackDomainReset, verb: callbackVerbMenu}.String()
}

func resetExecuteCallback(scope resetScope) string {
	return callbackAction{domain: callbackDomainReset, verb: callbackVerbExecute, scope: scope}.String()
}

func resetExecuteWithActionCallback(scope resetScope, action core.CreatorResetGroupAction) string {
	return callbackAction{domain: callbackDomainReset, verb: callbackVerbExecute, scope: scope, resetAction: action}.String()
}

func resetExportCallback() string {
	return callbackAction{domain: callbackDomainReset, verb: callbackVerbExport}.String()
}

func reportOpenCallback() string {
	return callbackAction{domain: callbackDomainReport, verb: callbackVerbOpen}.String()
}

func reportCancelCallback() string {
	return callbackAction{domain: callbackDomainReport, verb: callbackVerbCancel}.String()
}
