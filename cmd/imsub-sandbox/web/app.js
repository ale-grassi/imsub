let state = null;
let presets = [];
let activeChat = { kind: "dm", id: 100 };
let groupViewFilter = "all"; // "public" | "all" | String(userID)
let devOpen = false;
let devTab = "events";
let simOpen = false;
let membersPopOpen = false;
let showDeleted = false;
let pendingOAuthState = "";
let pendingOAuthMode = "creator";
let pendingShareReqID = 0;

// Cross-chat activity tracking (unread badges + new message slide-in animations).
const seenCountByChat = new Map();
const unreadByChat = new Map();
const lastRenderedMaxID = new Map();

// Preserve user's selections in the Simulate popover across state updates.
const simSelection = {
  broadcaster: "tw-alice",
  viewer: "tw-bob",
  joinUser: 400,
  joinGroup: -1001
};

const USER_META = {
  100: { role: "Creator", color: "av-purple", defaultTwitch: "tw-alice" },
  200: { role: "Subscriber", color: "av-blue", defaultTwitch: "tw-bob" },
  300: { role: "Viewer (IT)", color: "av-teal", defaultTwitch: "tw-charlie" },
  400: { role: "Unverified User", color: "av-orange", defaultTwitch: "" },
  500: { role: "Viewer", color: "av-pink", defaultTwitch: "" },
  777: { role: "Operator (Bypass)", color: "av-green", defaultTwitch: "" }
};

// Crisp monochrome SVG icons mapped from ImSub's 14 Telegram custom-emoji icon IDs.
const BUTTON_ICONS = {
  "5257991477358763590": `<svg class="tg_btn_svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6"/><polyline points="15 3 21 3 21 9"/><line x1="10" y1="14" x2="21" y2="3"/></svg>`,
  "5258420634785947640": `<svg class="tg_btn_svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polyline points="23 4 23 10 17 10"/><path d="M20.49 15a9 9 0 1 1-2.12-9.36L23 10"/></svg>`,
  "5258096772776991776": `<svg class="tg_btn_svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><line x1="4" y1="21" x2="4" y2="14"/><line x1="4" y1="10" x2="4" y2="3"/><line x1="12" y1="21" x2="12" y2="12"/><line x1="12" y1="8" x2="12" y2="3"/><line x1="20" y1="21" x2="20" y2="16"/><line x1="20" y1="12" x2="20" y2="3"/><line x1="1" y1="14" x2="7" y2="14"/><line x1="9" y1="8" x2="15" y2="8"/><line x1="17" y1="16" x2="23" y2="16"/></svg>`,
  "5258318620722733379": `<svg class="tg_btn_svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z"/></svg>`,
  "5275969776668134187": `<svg class="tg_btn_svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="10"/><line x1="4.93" y1="4.93" x2="19.07" y2="19.07"/></svg>`,
  "5879585266426973039": `<svg class="tg_btn_svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="10"/><line x1="2" y1="12" x2="22" y2="12"/><path d="M12 2a15.3 15.3 0 0 1 4 10 15.3 15.3 0 0 1-4 10 15.3 15.3 0 0 1-4-10 15.3 15.3 0 0 1 4-10z"/></svg>`,
  "5258084656674250503": `<svg class="tg_btn_svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M18.84 12.25l1.72-1.71a5 5 0 0 0-7.07-7.07l-1.72 1.71"/><path d="M5.17 11.75l-1.71 1.71a5 5 0 0 0 7.07 7.07l1.71-1.71"/><line x1="2" y1="2" x2="22" y2="22"/></svg>`,
  "5296348778012361146": `<svg class="tg_btn_svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M20.59 13.41l-7.17 7.17a2 2 0 0 1-2.83 0L2 12V2h10l8.59 8.59a2 2 0 0 1 0 2.82z"/><line x1="7" y1="7" x2="7.01" y2="7"/></svg>`,
  "5253959125838090076": `<svg class="tg_btn_svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M22 11.08V12a10 10 0 1 1-5.93-9.14"/><polyline points="22 4 12 14.01 9 11.01"/></svg>`,
  "5258123337149717894": `<svg class="tg_btn_svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="10"/><polyline points="12 6 12 12 16 14"/></svg>`,
  "5258513401784573443": `<svg class="tg_btn_svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M17 21v-2a4 4 0 0 0-4-4H5a4 4 0 0 0-4 4v2"/><circle cx="9" cy="7" r="4"/><path d="M23 21v-2a4 4 0 0 0-3-3.87"/><path d="M16 3.13a4 4 0 0 1 0 7.75"/></svg>`,
  "5258130763148172425": `<svg class="tg_btn_svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><polyline points="3 6 5 6 21 6"/><path d="M19 6l-1 14a2 2 0 0 1-2 2H8a2 2 0 0 1-2-2L5 6"/><path d="M10 11v6"/><path d="M14 11v6"/></svg>`,
  "5877307202888273539": `<svg class="tg_btn_svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4"/><polyline points="7 10 12 15 17 10"/><line x1="12" y1="15" x2="12" y2="3"/></svg>`,
  "5258236805890710909": `<svg class="tg_btn_svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><line x1="19" y1="12" x2="5" y2="12"/><polyline points="12 19 5 12 12 5"/></svg>`
};

const ICON_URL_CORNER = `<svg width="10" height="10" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round"><line x1="7" y1="17" x2="17" y2="7"/><polyline points="7 7 17 7 17 17"/></svg>`;
const ICON_COPY_CORNER = `<svg width="10" height="10" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><rect x="9" y="9" width="13" height="13" rx="2"/><path d="M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1"/></svg>`;
const ICON_EYE_LOCK = `<svg width="11" height="11" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="11" width="18" height="11" rx="2"/><path d="M7 11V7a5 5 0 0 1 10 0v4"/></svg>`;

// Clean, jargon-free scenario organization and guided story cards.
const SCENARIO_GROUPS = [
  { label: "Interactive", ids: ["playground"] },
  { label: "New Telegram UX", ids: ["request-chat-link", "ephemeral-join-notices", "group-migration"] },
  {
    label: "Everyday Flows",
    ids: [
      "baseline",
      "subend-immediate",
      "subend-grace-24h",
      "resub-during-grace",
      "policy-grace7d",
      "policy-switch-to-kick",
      "blocklist",
      "reset-viewer-and-creator"
    ]
  },
  {
    label: "Edge Cases & Safety Checks",
    ids: [
      "missed-subend-webhook",
      "grace-then-start",
      "creator-revoke-and-reconnect",
      "multi-group-unlink-one",
      "bootstrap-kick-policy",
      "displaced-twitch-account",
      "bot-rights-and-removal",
      "god-user-and-forum-link"
    ]
  }
];

const SCENARIO_META = {
  "playground": {
    title: "✨ Start Fresh (Interactive Playground)",
    focus: { kind: "dm", id: 100, filter: "all" }
  },
  "request-chat-link": {
    title: "Link a Group from DM (Native Picker)",
    summary: "Alice links VIP Lounge privately in DM without posting a single setup command inside the group.",
    steps: [
      "Alice connects Twitch and taps Link a group in DM",
      "Picks VIP Lounge via Telegram's native group picker",
      "Chooses Remove after 7 days — VIP Lounge stays 100% clean"
    ],
    focus: { kind: "dm", id: 100, filter: "all" },
    hints: [
      { label: "Alice's DM", kind: "dm", id: 100 },
      { label: "VIP Lounge (0 posts)", kind: "group", id: -1001, filter: "public" },
      { label: "Try: Join as Bob →", action: "bob-start", primary: true }
    ]
  },
  "ephemeral-join-notices": {
    title: "Private Join Notices (Zero Group Spam)",
    summary: "Three unverified users join under all 3 policies — every notice is private to the user & admins, with zero public chat clutter.",
    steps: [
      "Allow: Dave joins → private notice to Dave + Alice",
      "Remove after 7d: Eve joins → 7-day private warning to Eve + Alice",
      "Remove now: Charlie joins → removed, DMed, + admin notice to Alice"
    ],
    focus: { kind: "group", id: -1001, filter: "public" },
    hints: [
      { label: "Public view (0 msgs)", kind: "group", id: -1001, filter: "public", primary: true },
      { label: "Alice (Admin)", kind: "group", id: -1001, filter: "100" },
      { label: "Dave's view", kind: "group", id: -1001, filter: "400" },
      { label: "Charlie's DM", kind: "dm", id: 300 }
    ]
  },
  "group-migration": {
    title: "Basic Group → Supergroup Upgrade",
    summary: "Telegram upgrades Basic VIP to a supergroup; ImSub seamlessly migrates settings and keeps Bob tracked.",
    steps: [
      "Alice links Basic VIP and Bob joins via invite",
      "Telegram sends migrate_to_chat_id to supergroup",
      "ImSub preserves group policy & tracked members automatically"
    ],
    focus: { kind: "group", id: -1000000000042, filter: "all" },
    hints: [
      { label: "Upgraded Supergroup", kind: "group", id: -1000000000042 },
      { label: "Alice's DM", kind: "dm", id: 100 },
      { label: "Bob's DM", kind: "dm", id: 200 }
    ]
  },
  "baseline": {
    title: "Happy Path: Creator + Subscriber Joins VIP",
    summary: "Alice links Twitch & VIP Lounge, Bob connects Twitch, receives a 1-time invite, and joins VIP.",
    steps: [
      "Alice links Twitch creator account & VIP Lounge",
      "Bob runs /start and links his subscribed Twitch account",
      "Bob taps the invite link and joins VIP Lounge"
    ],
    focus: { kind: "dm", id: 200, filter: "all" },
    hints: [
      { label: "Bob's DM", kind: "dm", id: 200 },
      { label: "Alice's DM", kind: "dm", id: 100 },
      { label: "VIP Lounge", kind: "group", id: -1001 },
      { label: "Try: End Bob's sub", action: "end-bob-sub", primary: true }
    ]
  },
  "subend-immediate": {
    title: "Subscription Ends (Immediate Removal)",
    summary: "Grace period is Off: the instant Twitch reports Bob's sub ended, ImSub removes him from VIP and sends a DM.",
    steps: [
      "Bob is an active member of VIP Lounge",
      "Twitch sends channel.subscription.end",
      "ImSub removes Bob immediately and DMs him"
    ],
    focus: { kind: "dm", id: 200, filter: "all" },
    hints: [
      { label: "Bob's DM", kind: "dm", id: 200 },
      { label: "VIP Lounge", kind: "group", id: -1001 }
    ]
  },
  "subend-grace-24h": {
    title: "Subscription Ends (24h Grace Period)",
    summary: "Alice enabled a 24h grace period. Bob keeps access for 24 hours before the scheduled job removes him.",
    steps: [
      "Bob's sub ends → ImSub warns him he has 24h to renew",
      "Simulated clock jumps +25h past the deadline",
      "Grace job removes Bob from VIP and sends final DM"
    ],
    focus: { kind: "dm", id: 200, filter: "all" },
    hints: [
      { label: "Bob's DM", kind: "dm", id: 200 },
      { label: "Alice's DM", kind: "dm", id: 100 },
      { label: "VIP Lounge", kind: "group", id: -1001 }
    ]
  },
  "resub-during-grace": {
    title: "Resubscribes Before Grace Expires",
    summary: "Bob's sub ends under 24h grace, then he renews 12h later — ImSub cancels removal and he stays in VIP.",
    steps: [
      "Bob enters 24h grace window after sub ends",
      "+12h later: Bob resubscribes on Twitch",
      "+24h later: grace sweep runs — Bob stays in VIP!"
    ],
    focus: { kind: "dm", id: 200, filter: "all" },
    hints: [
      { label: "Bob's DM", kind: "dm", id: 200 },
      { label: "VIP Lounge", kind: "group", id: -1001 }
    ]
  },
  "grace-then-start": {
    title: "Using /start While in Grace Period",
    summary: "In a strict Remove Now group, Bob keeps access during his 24h grace even if he taps /start and chats in VIP.",
    steps: [
      "VIP uses Remove Now policy; Bob enters 24h grace",
      "Bob checks /start and sends a message in VIP Lounge",
      "ImSub respects his active grace and does not kick early"
    ],
    focus: { kind: "dm", id: 200, filter: "all" },
    hints: [
      { label: "Bob's DM", kind: "dm", id: 200 },
      { label: "VIP Lounge", kind: "group", id: -1001 },
      { label: "Try: Expire grace now", action: "jump-grace", primary: true }
    ]
  },
  "policy-grace7d": {
    title: "Unverified Member: 7-Day Warning & Removal",
    summary: "Dave joins VIP directly without verifying; 7 days later the sweep removes him automatically.",
    steps: [
      "VIP uses Remove after 7 days policy",
      "Dave joins unverified → receives private 7-day notice",
      "+7d later: sweep removes Dave from VIP"
    ],
    focus: { kind: "group", id: -1001, filter: "all" },
    hints: [
      { label: "VIP Lounge (All)", kind: "group", id: -1001, filter: "all" },
      { label: "Public view", kind: "group", id: -1001, filter: "public" }
    ]
  },
  "policy-switch-to-kick": {
    title: "Switching Group Policy to Remove Now",
    summary: "Dave joined while VIP was on Allow. Alice switches VIP to Remove Now in DM and the sweep clears unverified members.",
    steps: [
      "Dave joins VIP under Allow (tracked as unverified)",
      "Alice changes VIP policy to Remove Now in DM",
      "Enforcement sweep removes Dave retroactively"
    ],
    focus: { kind: "dm", id: 100, filter: "all" },
    hints: [
      { label: "Alice's DM", kind: "dm", id: 100 },
      { label: "VIP Lounge", kind: "group", id: -1001 }
    ]
  },
  "blocklist": {
    title: "Twitch Ban, Timeout & Unban Sync",
    summary: "Permanent Twitch bans kick immediately, temporary timeouts are ignored, and unbans lift the block cleanly.",
    steps: [
      "Permanent ban on Bob → kicked from VIP immediately",
      "Temporary timeout on Charlie → safely ignored",
      "Unban on Bob → removed from blocklist (no auto-invite)"
    ],
    focus: { kind: "dm", id: 200, filter: "all" },
    hints: [
      { label: "Bob's DM", kind: "dm", id: 200 },
      { label: "Alice's DM", kind: "dm", id: 100 },
      { label: "VIP Lounge", kind: "group", id: -1001 }
    ]
  },
  "reset-viewer-and-creator": {
    title: "Resetting Viewer & Creator Data",
    summary: "Bob wipes his viewer link in 1 tap; Alice resets her creator setup and chooses to remove tracked members.",
    steps: [
      "Bob runs /reset → confirms 1-tap viewer data deletion",
      "Alice runs /reset → picks Remove tracked members",
      "Background cleanup job removes remaining members"
    ],
    focus: { kind: "dm", id: 100, filter: "all" },
    hints: [
      { label: "Alice's DM", kind: "dm", id: 100 },
      { label: "Bob's DM", kind: "dm", id: 200 },
      { label: "VIP Lounge", kind: "group", id: -1001 }
    ]
  },
  "missed-subend-webhook": {
    title: "Missed Twitch Webhook Recovery",
    summary: "Twitch drops Bob's sub silently without sending a webhook — the periodic reconcile catches it and removes Bob.",
    steps: [
      "Bob's sub disappears silently on Twitch (no webhook)",
      "Periodic subscriber reconcile detects the lapsed sub",
      "ImSub enforces removal and notifies Bob cleanly"
    ],
    focus: { kind: "dm", id: 200, filter: "all" },
    hints: [
      { label: "Bob's DM", kind: "dm", id: 200 },
      { label: "VIP Lounge", kind: "group", id: -1001 }
    ]
  },
  "creator-revoke-and-reconnect": {
    title: "Twitch Auth Revoked & Reconnected",
    summary: "Alice revokes Twitch access and reconnects later — her 48h grace & blocklist settings are preserved intact.",
    steps: [
      "Alice configures 48h grace + blocklist sync",
      "Twitch revokes authorization → ImSub DMs reconnect link",
      "Alice reconnects → all settings stay preserved"
    ],
    focus: { kind: "dm", id: 100, filter: "all" },
    hints: [
      { label: "Alice's DM", kind: "dm", id: 100 }
    ]
  },
  "multi-group-unlink-one": {
    title: "Unlinking One of Two Groups",
    summary: "Alice links both VIP Lounge and Patrons, then unlinks VIP — Patrons keeps working and Twitch webhooks stay active.",
    steps: [
      "Alice links VIP Lounge and Patrons",
      "Unlinks VIP Lounge while keeping members",
      "Patrons remains active with full EventSub sync"
    ],
    focus: { kind: "dm", id: 100, filter: "all" },
    hints: [
      { label: "Alice's DM", kind: "dm", id: 100 },
      { label: "Patrons", kind: "group", id: -1002 },
      { label: "VIP Lounge", kind: "group", id: -1001 }
    ]
  },
  "bootstrap-kick-policy": {
    title: "Linking a Group With Existing Members",
    summary: "VIP already has 5 people when linked under Remove Now: subscriber Bob stays, non-sub Charlie & unlinked Dave are removed.",
    steps: [
      "Bob (sub), Charlie (non-sub), Dave (unlinked) already in VIP",
      "Alice links VIP under Remove Now",
      "ImSub keeps Alice + Bob, removes Charlie + Dave"
    ],
    focus: { kind: "group", id: -1001, filter: "all" },
    hints: [
      { label: "VIP Lounge", kind: "group", id: -1001 },
      { label: "Alice's DM", kind: "dm", id: 100 }
    ]
  },
  "displaced-twitch-account": {
    title: "Same Twitch Account Linked by Another User",
    summary: "Eve links Bob's Twitch account from a different Telegram user — Bob loses VIP access and Eve gets a fresh invite.",
    steps: [
      "Bob is in VIP using his Twitch account",
      "Eve runs /start and links the same Twitch account",
      "ImSub removes Bob from VIP and invites Eve instead"
    ],
    focus: { kind: "dm", id: 500, filter: "all" },
    hints: [
      { label: "Eve's DM", kind: "dm", id: 500 },
      { label: "Bob's DM", kind: "dm", id: 200 },
      { label: "VIP Lounge", kind: "group", id: -1001 }
    ]
  },
  "bot-rights-and-removal": {
    title: "Bot Loses Admin Rights or Is Removed",
    summary: "When ImSub loses Ban permission Alice gets alerted; when removed from the group it auto-unlinks cleanly.",
    steps: [
      "ImSub loses Restrict/Ban permission → warns Alice",
      "ImSub is removed from VIP Lounge",
      "ImSub unlinks VIP automatically and notifies Alice"
    ],
    focus: { kind: "dm", id: 100, filter: "all" },
    hints: [
      { label: "Alice's DM", kind: "dm", id: 100 },
      { label: "VIP Lounge", kind: "group", id: -1001 }
    ]
  },
  "god-user-and-forum-link": {
    title: "Operator Bypass & Forum Topic Link",
    summary: "Operator gets VIP access without linking Twitch, and Alice links a specific topic (#42) inside a Telegram Forum.",
    steps: [
      "Alice links Topic #42 inside Creator Forum",
      "Operator runs /start without any Twitch account",
      "ImSub grants Operator direct invite links"
    ],
    focus: { kind: "dm", id: 777, filter: "all" },
    hints: [
      { label: "Operator's DM", kind: "dm", id: 777 },
      { label: "Creator Forum", kind: "group", id: -1003 }
    ]
  }
};

function escapeHTML(str) {
  return String(str || "").replace(/[&<>"']/g, c => ({
    "&": "&amp;", "<": "&lt;", ">": "&gt;", "\"": "&quot;", "'": "&#39;"
  }[c]));
}

function showToast(msg, opts) {
  const options = typeof opts === "boolean" ? { isErr: opts } : (opts || {});
  const el = document.getElementById("toastBar");
  el.classList.toggle("error", !!options.isErr);
  el.innerHTML = `<span>${escapeHTML(msg)}</span>` +
    (options.jump ? `<button class="toast_jump" id="toastJumpBtn">${escapeHTML(options.jump.label)}</button>` : "");
  el.classList.remove("hidden");
  if (options.jump) {
    document.getElementById("toastJumpBtn").onclick = () => {
      openChat(options.jump.kind, options.jump.id, options.jump.filter);
      el.classList.add("hidden");
    };
  }
  clearTimeout(window.__toastTimer);
  window.__toastTimer = setTimeout(() => el.classList.add("hidden"), options.jump ? 6000 : 3800);
}

async function api(path, body) {
  const opts = body !== undefined
    ? { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) }
    : { method: "GET" };
  const res = await fetch(path, opts);
  const data = await res.json();
  if (!res.ok) {
    showToast(data.error || ("HTTP " + res.status), { isErr: true });
    throw new Error(data.error || res.status);
  }
  return data;
}

// --- Data helpers ---

function humanUsers() {
  return (state?.telegram?.users || []).filter(u => !u.is_bot && u.id !== 999001);
}

function groupChats() {
  return (state?.telegram?.chats || []).filter(c => c.type !== "private");
}

function userByID(id) {
  return (state?.telegram?.users || []).find(u => u.id === id);
}

function userName(id) {
  const u = userByID(id);
  return u ? u.first_name : ("User " + id);
}

function userMeta(id) {
  return USER_META[id] || { role: "Telegram User", color: "av-slate", defaultTwitch: "" };
}

function summaryCreatorByOwner(uid) {
  return (state?.summary?.creators || []).find(c => c.owner_telegram_id === uid);
}

function summaryUser(uid) {
  return (state?.summary?.users || []).find(u => u.telegram_id === uid);
}

function summaryGroup(chatID) {
  return (state?.summary?.groups || []).find(g => g.chat_id === chatID);
}

function groupTitle(chatID) {
  const c = groupChats().find(g => g.id === chatID);
  return c ? c.title : ("Group " + chatID);
}

function formatPolicy(policy) {
  switch (policy) {
    case "observe":
    case "observe_warn":
      return "Allow";
    case "grace_7d":
      return "Remove after 7d";
    case "kick":
      return "Remove now";
    default:
      return policy || "Allow";
  }
}

function policyTone(policy) {
  if (policy === "kick") return "danger";
  if (policy === "grace_7d") return "warn";
  return "info";
}

function formatGraceLeft(dueISO) {
  if (!dueISO || !state?.now) return "";
  const diffMs = new Date(dueISO).getTime() - new Date(state.now).getTime();
  if (diffMs <= 0) return "due now";
  const mins = Math.round(diffMs / 60000);
  if (mins < 90) return `${mins}m left`;
  const hrs = Math.round(mins / 60);
  if (hrs < 48) return `${hrs}h left`;
  const days = Math.round(hrs / 24);
  return `${days}d left`;
}

function formatTimeHHMM(iso) {
  if (!iso) return "";
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  return d.toISOString().slice(11, 16);
}

function formatTimeJump(prevISO, curISO) {
  const prev = new Date(prevISO).getTime();
  const cur = new Date(curISO).getTime();
  if (!prev || !cur) return "";
  const diffMin = Math.round((cur - prev) / 60000);
  if (diffMin < 5) return "";
  let deltaLabel = "";
  if (diffMin < 90) deltaLabel = `+${diffMin}m later`;
  else if (diffMin < 48 * 60) deltaLabel = `+${Math.round(diffMin / 60)}h later`;
  else {
    const days = Math.floor(diffMin / (24 * 60));
    const remH = Math.round((diffMin - days * 24 * 60) / 60);
    deltaLabel = remH > 0 ? `+${days}d ${remH}h later` : `+${days}d later`;
  }
  const d = new Date(curISO);
  const stamp = d.toLocaleDateString("en-US", { month: "short", day: "numeric", timeZone: "UTC" }) +
    ", " + d.toISOString().slice(11, 16) + " UTC";
  return `${stamp} · ${deltaLabel}`;
}

function visibleMessagesForChat(chatID) {
  const all = (state?.telegram?.messages && state.telegram.messages[String(chatID)]) || [];
  return showDeleted ? all : all.filter(m => !m.deleted);
}

// --- Activity & Navigation ---

function snapshotBaselineCounts() {
  seenCountByChat.clear();
  unreadByChat.clear();
  lastRenderedMaxID.clear();
  if (!state?.telegram?.chats) return;
  for (const ch of state.telegram.chats) {
    const msgs = visibleMessagesForChat(ch.id);
    seenCountByChat.set(ch.id, msgs.length);
    lastRenderedMaxID.set(ch.id, msgs.length ? msgs[msgs.length - 1].id : 0);
  }
}

function applyStateUpdate(nextState, actionToast) {
  const prevSeen = new Map(seenCountByChat);
  state = nextState;

  let jumpTarget = null;
  for (const ch of state.telegram.chats || []) {
    const msgs = visibleMessagesForChat(ch.id);
    const oldCount = prevSeen.get(ch.id) || 0;
    const delta = msgs.length - oldCount;
    seenCountByChat.set(ch.id, msgs.length);

    if (delta > 0 && ch.id !== activeChat.id) {
      unreadByChat.set(ch.id, (unreadByChat.get(ch.id) || 0) + delta);
      if (!jumpTarget) {
        const isGroup = ch.type !== "private";
        jumpTarget = {
          kind: isGroup ? "group" : "dm",
          id: ch.id,
          label: isGroup ? `Open ${ch.title} →` : `Open ${userName(ch.id)}'s DM →`,
          chatLabel: isGroup ? ch.title : `${userName(ch.id)}'s DM`,
          delta
        };
      }
    }
  }

  renderAll();

  // After rendering the active chat, mark its latest message ID as rendered.
  const activeMsgs = visibleMessagesForChat(activeChat.id);
  lastRenderedMaxID.set(activeChat.id, activeMsgs.length ? activeMsgs[activeMsgs.length - 1].id : 0);

  if (actionToast && jumpTarget) {
    showToast(`${actionToast} (+${jumpTarget.delta} in ${jumpTarget.chatLabel})`, { jump: jumpTarget });
  } else if (actionToast) {
    showToast(actionToast);
  } else if (jumpTarget) {
    showToast(`${jumpTarget.delta} new ${jumpTarget.delta === 1 ? "message" : "messages"} in ${jumpTarget.chatLabel}`, { jump: jumpTarget });
  }
}

function openChat(kind, id, filter) {
  activeChat = { kind, id };
  if (filter) groupViewFilter = filter;
  else if (kind === "dm") groupViewFilter = "all";
  membersPopOpen = false;
  unreadByChat.delete(id);
  const msgs = visibleMessagesForChat(id);
  lastRenderedMaxID.set(id, msgs.length ? msgs[msgs.length - 1].id : 0);
  document.getElementById("sidebar").classList.remove("open");
  renderAll();
}

function focusScenarioDefault(presetID) {
  const f = SCENARIO_META[presetID]?.focus;
  if (f) {
    if (f.kind === "group" && groupChats().some(c => c.id === f.id)) {
      activeChat = { kind: "group", id: f.id };
      groupViewFilter = f.filter || "all";
      return;
    }
    if (f.kind === "dm" && humanUsers().some(u => u.id === f.id)) {
      activeChat = { kind: "dm", id: f.id };
      groupViewFilter = "all";
      return;
    }
  }
  activeChat = { kind: "dm", id: humanUsers()[0]?.id || 100 };
  groupViewFilter = "all";
}

async function loadPreset(id, silent) {
  state = await api("/api/preset", { id });
  document.getElementById("presetSelect").value = id;
  focusScenarioDefault(id);
  snapshotBaselineCounts();
  membersPopOpen = false;
  simOpen = false;
  renderAll();
  if (!silent) {
    const title = SCENARIO_META[id]?.title || presets.find(p => p.id === id)?.title || id;
    showToast("Loaded: " + title);
  }
}

// --- Topbar & Simulate Popover ---

function renderTopbar() {
  const d = new Date(state.now);
  const datePart = d.toLocaleDateString("en-US", { month: "short", day: "numeric", timeZone: "UTC" });
  document.getElementById("clockPill").textContent = `${datePart}, ${d.toISOString().slice(11, 16)} UTC`;

  const devBtn = document.getElementById("devToggleBtn");
  devBtn.classList.toggle("active", devOpen);
  devBtn.setAttribute("aria-expanded", String(devOpen));
  document.getElementById("devDrawer").classList.toggle("hidden", !devOpen);

  const simBtn = document.getElementById("simulateToggleBtn");
  simBtn.classList.toggle("active", simOpen);
  simBtn.setAttribute("aria-expanded", String(simOpen));
  document.getElementById("simulatePopover").classList.toggle("hidden", !simOpen);

  const hasGrace = (state.summary?.pending_grace || []).length > 0;
  document.getElementById("simulateGraceDot").classList.toggle("hidden", !hasGrace);

  const startFreshBtn = document.getElementById("startFreshBtn");
  startFreshBtn.classList.toggle("hidden", state.scenario === "playground");
}

function renderSimulatePopover() {
  if (!simOpen) return;
  const pop = document.getElementById("simulatePopover");
  const twUsers = state.twitch?.users || [];
  const humans = humanUsers();
  const groups = groupChats();

  if (!twUsers.some(u => u.id === simSelection.broadcaster) && twUsers[0]) {
    simSelection.broadcaster = twUsers[0].id;
  }
  if (!twUsers.some(u => u.id === simSelection.viewer) && twUsers[1]) {
    simSelection.viewer = twUsers[1].id;
  }
  if (!humans.some(u => u.id === simSelection.joinUser) && humans[0]) {
    simSelection.joinUser = humans[0].id;
  }
  if (!groups.some(g => g.id === simSelection.joinGroup) && groups[0]) {
    simSelection.joinGroup = groups[0].id;
  }

  const graceList = state.summary?.pending_grace || [];
  const nextGrace = graceList[0];
  const graceLabel = nextGrace
    ? `Expire ${nextGrace.user_name || nextGrace.twitch_user_id}'s grace (${formatGraceLeft(nextGrace.due_at)})`
    : "Expire grace (none pending)";

  const twOpts = selected => twUsers.map(u =>
    `<option value="${escapeHTML(u.id)}" ${u.id === selected ? "selected" : ""}>${escapeHTML(u.display_name)}</option>`
  ).join("");

  pop.innerHTML = `
    <div class="sim_section">
      <div class="sim_section_title"><span>Twitch Event</span><span>Webhook</span></div>
      <div class="sim_row">
        <select id="simBroadcaster" title="Creator channel">${twOpts(simSelection.broadcaster)}</select>
        <select id="simViewer" title="Viewer account">${twOpts(simSelection.viewer)}</select>
      </div>
      <div class="sim_grid">
        <button class="btn sm primary" data-sim-es="channel.subscribe">Subscribe</button>
        <button class="btn sm warn" data-sim-es="channel.subscription.end">End Sub</button>
        <button class="btn sm danger" data-sim-es="channel.ban">Permanent Ban</button>
        <button class="btn sm" data-sim-es="channel.unban">Unban</button>
      </div>
    </div>

    <div class="sim_section">
      <div class="sim_section_title"><span>Telegram Group</span><span>Direct Action</span></div>
      <div class="sim_row">
        <select id="simJoinUser">${humans.map(u => `<option value="${u.id}" ${u.id === simSelection.joinUser ? "selected" : ""}>${escapeHTML(u.first_name)}</option>`).join("")}</select>
        <select id="simJoinGroup">${groups.map(g => `<option value="${g.id}" ${g.id === simSelection.joinGroup ? "selected" : ""}>${escapeHTML(g.title)}</option>`).join("")}</select>
      </div>
      <div class="sim_grid">
        <button class="btn sm" id="simDirectJoinBtn">Join unverified</button>
        <button class="btn sm" id="simLeaveGrpBtn">Leave group</button>
      </div>
    </div>

    <div class="sim_section">
      <div class="sim_section_title"><span>Time &amp; Background Sync</span></div>
      <div class="sim_row">
        <button class="btn sm warn full" id="simJumpGraceBtn" ${nextGrace ? "" : "disabled"}>${escapeHTML(graceLabel)}</button>
      </div>
      <div class="sim_grid">
        <button class="btn sm" data-sim-adv="24h">+24h &amp; sweep</button>
        <button class="btn sm" data-sim-adv="169h">+7d &amp; sweep</button>
        <button class="btn sm" id="simReconcileBtn" style="grid-column: span 2">Sync Twitch Subscribers Now</button>
      </div>
    </div>`;

  document.getElementById("simBroadcaster").onchange = e => { simSelection.broadcaster = e.target.value; };
  document.getElementById("simViewer").onchange = e => { simSelection.viewer = e.target.value; };
  document.getElementById("simJoinUser").onchange = e => { simSelection.joinUser = Number(e.target.value); };
  document.getElementById("simJoinGroup").onchange = e => { simSelection.joinGroup = Number(e.target.value); };

  pop.querySelectorAll("[data-sim-es]").forEach(btn => {
    btn.onclick = async () => {
      const evType = btn.dataset.simEs;
      simOpen = false;
      const resp = await api("/api/eventsub", {
        subscription_type: evType,
        broadcaster_user_id: simSelection.broadcaster,
        user_id: simSelection.viewer,
        is_permanent: true,
        mutate_twitch_truth: true
      });
      const vName = twUsers.find(u => u.id === simSelection.viewer)?.display_name || simSelection.viewer;
      const labels = {
        "channel.subscribe": `${vName} subscribed on Twitch`,
        "channel.subscription.end": `${vName}'s subscription ended`,
        "channel.ban": `${vName} was permanently banned on Twitch`,
        "channel.unban": `${vName} was unbanned on Twitch`
      };
      applyStateUpdate(resp.state, labels[evType] || "Twitch event delivered");
    };
  });

  document.getElementById("simDirectJoinBtn").onclick = async () => {
    simOpen = false;
    const next = await api("/api/group/join", { chat_id: simSelection.joinGroup, user_id: simSelection.joinUser });
    applyStateUpdate(next, `${userName(simSelection.joinUser)} joined ${groupTitle(simSelection.joinGroup)} unverified`);
  };

  document.getElementById("simLeaveGrpBtn").onclick = async () => {
    simOpen = false;
    const next = await api("/api/group/leave", { chat_id: simSelection.joinGroup, user_id: simSelection.joinUser });
    applyStateUpdate(next, `${userName(simSelection.joinUser)} left ${groupTitle(simSelection.joinGroup)}`);
  };

  document.getElementById("simJumpGraceBtn").onclick = async () => {
    simOpen = false;
    const next = await api("/api/clock/jump-grace", {});
    applyStateUpdate(next, "Grace deadline expired and removal job ran");
  };

  pop.querySelectorAll("[data-sim-adv]").forEach(btn => {
    btn.onclick = async () => {
      simOpen = false;
      const dur = btn.dataset.simAdv;
      const next = await api("/api/clock/advance", { duration: dur, run_elapsed_jobs: true });
      applyStateUpdate(next, `Fast-forwarded ${dur === "169h" ? "+7d" : "+24h"} and ran scheduled sweeps`);
    };
  });

  document.getElementById("simReconcileBtn").onclick = async () => {
    simOpen = false;
    const next = await api("/api/job/run", { name: "reconcile_subscribers" });
    applyStateUpdate(next, "Synced Twitch subscribers");
  };
}

// --- Scenario Story Card (Playground Checklist or Guided Story) ---

function renderStoryCard() {
  const el = document.getElementById("storyCard");
  if (state.scenario === "playground") {
    const hasCreator = (state.summary?.creators || []).length > 0;
    const hasGroup = (state.summary?.groups || []).some(g => g.linked);
    const bob = summaryUser(200);
    const bobJoined = !!(bob && bob.linked_twitch_id && (bob.in_groups || []).length > 0);
    const bobSubEnded = !!(bob && (
      (bob.kicked_from_groups || []).length > 0 ||
      bob.pending_grace_due_at ||
      (bob.linked_twitch_id && !(bob.subscribed_to || []).length)
    ));

    const steps = [
      { done: hasCreator, text: "Connect Alice as Creator (/creator)", act: () => openChat("dm", 100) },
      { done: hasGroup, text: "Link VIP Lounge via Alice's DM", act: () => openChat("dm", 100) },
      { done: bobJoined, text: "Join VIP as Bob (/start in Bob's DM)", act: () => openChat("dm", 200) },
      { done: bobSubEnded, text: "Simulate Bob's sub ending (⚡ Simulate)", act: () => { simOpen = true; renderTopbar(); renderSimulatePopover(); } }
    ];

    el.innerHTML = `
      <div class="story_summary">Walk through ImSub step by step — tasks check off automatically:</div>
      <ul class="story_steps">
        ${steps.map((s, idx) => `
          <li class="story_step clickable ${s.done ? "done" : ""}" data-pg-step="${idx}">
            <span class="step_mark">${s.done ? "✓" : (idx + 1)}</span>
            <span>${escapeHTML(s.text)}</span>
          </li>`).join("")}
      </ul>`;
    el.querySelectorAll("[data-pg-step]").forEach(li => {
      li.onclick = () => steps[Number(li.dataset.pgStep)].act();
    });
    return;
  }

  const meta = SCENARIO_META[state.scenario];
  const cur = presets.find(p => p.id === state.scenario);
  if (!meta && !cur) {
    el.innerHTML = `<p class="muted">Custom sandbox state.</p>`;
    return;
  }
  const summary = meta?.summary || cur?.description || "";
  const stepsHTML = meta?.steps?.length
    ? `<ul class="story_steps">${meta.steps.map((s, i) => `
        <li class="story_step">
          <span class="step_mark">${i + 1}</span>
          <span>${escapeHTML(s)}</span>
        </li>`).join("")}</ul>`
    : "";
  const hints = meta?.hints || [];
  const hintsHTML = hints.length
    ? `<div class="story_hint">${hints.map((h, i) =>
        `<button class="hint_btn ${h.primary ? "primary" : ""}" data-hint-idx="${i}">${escapeHTML(h.label)}</button>`
      ).join("")}</div>`
    : "";

  el.innerHTML = `<div class="story_summary">${escapeHTML(summary)}</div>${stepsHTML}${hintsHTML}`;
  el.querySelectorAll("[data-hint-idx]").forEach(btn => {
    btn.onclick = async () => {
      const h = hints[Number(btn.dataset.hintIdx)];
      if (h.action === "end-bob-sub") {
        await triggerBobSubEnd();
        return;
      }
      if (h.action === "jump-grace") {
        const next = await api("/api/clock/jump-grace", {});
        applyStateUpdate(next, "Grace deadline expired and removal job ran");
        return;
      }
      if (h.action === "bob-start") {
        openChat("dm", 200);
        const next = await api("/api/message", { user_id: 200, chat_id: 200, text: "/start" });
        applyStateUpdate(next);
        return;
      }
      if (h.kind) openChat(h.kind, h.id, h.filter);
    };
  });
}

async function triggerBobSubEnd() {
  const resp = await api("/api/eventsub", {
    subscription_type: "channel.subscription.end",
    broadcaster_user_id: "tw-alice",
    user_id: "tw-bob",
    is_permanent: true,
    mutate_twitch_truth: true
  });
  applyStateUpdate(resp.state, "Bob's Twitch subscription ended");
}

// --- Sidebar Live Status Lists ---

function liveUserSubtitle(u) {
  const creator = summaryCreatorByOwner(u.id);
  if (creator) {
    if (creator.auth_status === "reconnect_required") return "Creator · Reconnect required";
    const parts = [`Creator · ${creator.group_count} ${creator.group_count === 1 ? "group" : "groups"}`];
    if (creator.grace && creator.grace !== "off") parts.push(`${creator.grace} grace`);
    return parts.join(" · ");
  }
  const us = summaryUser(u.id);
  if (us) {
    if (us.pending_grace_due_at) return `⏳ Grace (${formatGraceLeft(us.pending_grace_due_at)})`;
    if ((us.banned_by || []).length) return "Banned on Twitch";
    if (us.linked_twitch_login) {
      const subbed = (us.subscribed_to || []).length > 0;
      if ((us.in_groups || []).length) {
        return `${subbed ? "Subscribed" : "Linked"} · In ${groupTitle(us.in_groups[0])}`;
      }
      if ((us.kicked_from_groups || []).length) {
        return `Removed from ${groupTitle(us.kicked_from_groups[0])}`;
      }
      return subbed ? `Subscribed (@${us.linked_twitch_login})` : `Linked (@${us.linked_twitch_login})`;
    }
    if ((us.in_groups || []).length) return `Unverified · In ${groupTitle(us.in_groups[0])}`;
    if ((us.kicked_from_groups || []).length) return `Removed from ${groupTitle(us.kicked_from_groups[0])}`;
  }
  if (u.id === 100) return "Creator (not connected yet)";
  if (u.id === 200) return "Twitch sub (not linked yet)";
  return userMeta(u.id).role;
}

function liveGroupSubtitle(c) {
  const gs = summaryGroup(c.id);
  const msgs = visibleMessagesForChat(c.id);
  const ephCount = msgs.filter(m => m.ephemeral_user_id > 0).length;
  const pubCount = msgs.length - ephCount;
  if (!gs) return "Telegram group";
  const parts = [];
  if (gs.linked) {
    const rightsBad = (gs.bot_status !== "administrator" && gs.bot_status !== "creator") || !gs.bot_can_restrict;
    parts.push(rightsBad ? "⚠️ Missing rights" : formatPolicy(gs.policy));
  } else {
    parts.push("Not linked");
  }
  parts.push(`${gs.active_member_count} members`);
  if (pubCount === 0 && ephCount > 0) parts.push(`${ephCount} private`);
  return parts.join(" · ");
}

function groupDotClass(c) {
  const gs = summaryGroup(c.id);
  if (!gs || !gs.linked) return "idle";
  const rightsOk = (gs.bot_status === "administrator" || gs.bot_status === "creator") && gs.bot_can_invite && gs.bot_can_restrict;
  return rightsOk ? "ok" : "warn";
}

function isUserActiveInScene(u) {
  if (activeChat.kind === "dm" && activeChat.id === u.id) return true;
  if (visibleMessagesForChat(u.id).length > 0) return true;
  if (unreadByChat.get(u.id) > 0) return true;
  if (summaryCreatorByOwner(u.id)) return true;
  const us = summaryUser(u.id);
  if (us && (us.linked_twitch_id || (us.in_groups || []).length > 0 || (us.kicked_from_groups || []).length > 0 || us.pending_grace_due_at)) {
    return true;
  }
  // In playground, keep core trio (Alice, Bob, Dave) visible upfront.
  if (state.scenario === "playground" && (u.id === 100 || u.id === 200 || u.id === 400)) return true;
  return false;
}

function isGroupActiveInScene(c) {
  if (activeChat.kind === "group" && activeChat.id === c.id) return true;
  if (visibleMessagesForChat(c.id).length > 0) return true;
  if (unreadByChat.get(c.id) > 0) return true;
  const gs = summaryGroup(c.id);
  if (gs && gs.linked) return true;
  if (c.id === -1001 && (state.scenario === "playground" || groupChats().every(g => !summaryGroup(g.id)?.linked))) {
    return true;
  }
  return false;
}

function renderChatRowDM(u) {
  const meta = userMeta(u.id);
  const count = visibleMessagesForChat(u.id).length;
  const unread = unreadByChat.get(u.id) || 0;
  const isActive = activeChat.kind === "dm" && activeChat.id === u.id;
  const badge = unread > 0
    ? `<span class="unread_badge">+${unread}</span>`
    : (count > 0 ? `<span class="count_badge">${count}</span>` : "");
  return `
    <button class="chat_item ${isActive ? "active" : ""}" data-kind="dm" data-id="${u.id}">
      <div class="avatar ${meta.color}">${escapeHTML((u.first_name || "?")[0])}</div>
      <div class="chat_item_body">
        <div class="chat_item_top">
          <span class="chat_item_name">${escapeHTML(u.first_name)}</span>
          ${badge}
        </div>
        <div class="chat_item_sub">${escapeHTML(liveUserSubtitle(u))}</div>
      </div>
    </button>`;
}

function renderChatRowGroup(c) {
  const count = visibleMessagesForChat(c.id).length;
  const unread = unreadByChat.get(c.id) || 0;
  const isActive = activeChat.kind === "group" && activeChat.id === c.id;
  const badge = unread > 0
    ? `<span class="unread_badge">+${unread}</span>`
    : (count > 0 ? `<span class="count_badge">${count}</span>` : "");
  return `
    <button class="chat_item ${isActive ? "active" : ""}" data-kind="group" data-id="${c.id}">
      <div class="avatar av-slate">#<span class="av_dot ${groupDotClass(c)}"></span></div>
      <div class="chat_item_body">
        <div class="chat_item_top">
          <span class="chat_item_name">${escapeHTML(c.title)}</span>
          ${badge}
        </div>
        <div class="chat_item_sub">${escapeHTML(liveGroupSubtitle(c))}</div>
      </div>
    </button>`;
}

function renderSidebarLists() {
  const users = humanUsers();
  const activeUsers = users.filter(isUserActiveInScene);
  const idleUsers = users.filter(u => !isUserActiveInScene(u));

  const groups = groupChats();
  const activeGroups = groups.filter(isGroupActiveInScene);
  const idleGroups = groups.filter(c => !isGroupActiveInScene(c));

  document.getElementById("dmChatList").innerHTML = activeUsers.map(renderChatRowDM).join("");
  document.getElementById("groupChatList").innerHTML = activeGroups.map(renderChatRowGroup).join("");

  const moreBox = document.getElementById("moreChatsBox");
  const idleTotal = idleUsers.length + idleGroups.length;
  if (idleTotal > 0) {
    moreBox.classList.remove("hidden");
    document.getElementById("moreChatsSummary").textContent = `More people & groups (${idleTotal})`;
    document.getElementById("moreChatsList").innerHTML =
      idleUsers.map(renderChatRowDM).join("") +
      idleGroups.map(renderChatRowGroup).join("");
  } else {
    moreBox.classList.add("hidden");
  }

  document.querySelectorAll(".chat_item").forEach(btn => {
    btn.onclick = () => openChat(btn.dataset.kind, Number(btn.dataset.id));
  });
}

// --- Chat Stage, Live Header Pills & Telegram Timeline ---

function renderChatStage() {
  if (activeChat.kind === "group" && !groupChats().some(c => c.id === activeChat.id)) {
    const first = groupChats()[0];
    activeChat = first ? { kind: "group", id: first.id } : { kind: "dm", id: 100 };
  }
  if (activeChat.kind === "dm" && !humanUsers().some(u => u.id === activeChat.id)) {
    activeChat = { kind: "dm", id: humanUsers()[0]?.id || 100 };
  }

  const avatarEl = document.getElementById("chatHeaderAvatar");
  const titleEl = document.getElementById("chatHeaderTitle");
  const subEl = document.getElementById("chatHeaderSub");
  const rightEl = document.getElementById("chatHeaderRight");
  const ephBar = document.getElementById("ephemeralBar");
  const senderSel = document.getElementById("groupSenderSelect");
  const inputEl = document.getElementById("chatInput");
  const kbBar = document.getElementById("replyKeyboardBar");
  const actionsBar = document.getElementById("quickActionsBar");

  const rawMsgs = visibleMessagesForChat(activeChat.id);

  if (activeChat.kind === "dm") {
    const u = userByID(activeChat.id) || { id: activeChat.id, first_name: "User" };
    const meta = userMeta(u.id);
    avatarEl.className = "avatar lg " + meta.color;
    avatarEl.innerHTML = escapeHTML((u.first_name || "?")[0]);
    titleEl.textContent = `${u.first_name} ↔ ImSub`;
    subEl.textContent = `@${u.username || "user"} · Direct chat with @${state.telegram.bot_user.username}`;

    // Live DM status pills in header
    const pills = [];
    const creator = summaryCreatorByOwner(u.id);
    const us = summaryUser(u.id);
    if (creator) {
      pills.push(`<span class="hdr_pill info">Creator: @${escapeHTML(creator.login)}</span>`);
      if (creator.auth_status === "reconnect_required") {
        pills.push(`<span class="hdr_pill danger">Reconnect required</span>`);
      } else {
        pills.push(`<span class="hdr_pill ${creator.grace !== "off" ? "warn" : ""}">Grace: ${escapeHTML(creator.grace)}</span>`);
        if (creator.blocklist_sync) pills.push(`<span class="hdr_pill ok">Blocklist: On</span>`);
      }
    } else if (us?.linked_twitch_login) {
      pills.push(`<span class="hdr_pill info">Twitch: @${escapeHTML(us.linked_twitch_login)}</span>`);
      if (us.pending_grace_due_at) {
        pills.push(`<span class="hdr_pill warn">Grace: ${escapeHTML(formatGraceLeft(us.pending_grace_due_at))}</span>`);
      } else if ((us.banned_by || []).length) {
        pills.push(`<span class="hdr_pill danger">Banned</span>`);
      } else if ((us.subscribed_to || []).length) {
        pills.push(`<span class="hdr_pill ok">Subscribed ✓</span>`);
      } else {
        pills.push(`<span class="hdr_pill">Not subscribed</span>`);
      }
    } else {
      pills.push(`<span class="hdr_pill">Not linked yet</span>`);
    }
    rightEl.innerHTML = pills.join("");

    ephBar.classList.add("hidden");
    senderSel.classList.add("hidden");
    inputEl.placeholder = `Message ImSub as ${u.first_name}...`;

    // Active RequestChat reply keyboard if present
    const kbs = (state.telegram.active_keyboards && state.telegram.active_keyboards[String(u.id)]) || [];
    if (kbs.length) {
      kbBar.classList.remove("hidden");
      kbBar.innerHTML = `<span class="reply_kb_label">Telegram Picker:</span>` +
        kbs.map(rc => `<button class="reply_kb_btn" data-reqid="${rc.request_id}">${BUTTON_ICONS["5258513401784573443"]}${escapeHTML(rc.label)}</button>`).join("");
      kbBar.querySelectorAll("button").forEach(btn => {
        btn.onclick = () => openShareChatModal(Number(btn.dataset.reqid));
      });
    } else {
      kbBar.classList.add("hidden");
      kbBar.innerHTML = "";
    }

    // Authentic Telegram DM command bar ONLY
    actionsBar.innerHTML = `
      <span class="cmd_label">Commands</span>
      <button class="cmd_chip" data-dm="/start">/start</button>
      <button class="cmd_chip" data-dm="/creator">/creator</button>
      <button class="cmd_chip" data-dm="/info">/info</button>
      <button class="cmd_chip" data-dm="/reset">/reset</button>`;
    actionsBar.querySelectorAll("[data-dm]").forEach(btn => {
      btn.onclick = async () => {
        const next = await api("/api/message", { user_id: activeChat.id, chat_id: activeChat.id, text: btn.dataset.dm });
        applyStateUpdate(next);
      };
    });

    renderBubbles(rawMsgs, activeChat.id, activeChat.id, 0);
    return;
  }

  // Group Chat View
  const chat = groupChats().find(c => c.id === activeChat.id);
  const gs = summaryGroup(chat.id);
  const members = (state.telegram.members && state.telegram.members[String(chat.id)]) || [];
  const activeMembers = members.filter(m => m.status !== "left" && m.status !== "kicked");
  const adminIDs = new Set(members.filter(m => m.status === "creator" || m.status === "administrator").map(m => m.user_id));

  avatarEl.className = "avatar lg av-slate";
  avatarEl.innerHTML = `#<span class="av_dot ${groupDotClass(chat)}"></span>`;
  titleEl.textContent = chat.title + (chat.is_forum ? " (Forum)" : "");
  subEl.textContent = gs?.linked
    ? `Managed by @${gs.creator_login} · ${gs.tracked_count} tracked · ${gs.untracked_count} unverified`
    : `${chat.type === "group" ? "Basic group" : "Supergroup"} · Not managed by ImSub`;

  // Live Group status pills + Members popover
  const gpills = [];
  if (gs?.linked) {
    gpills.push(`<span class="hdr_pill ok">● Linked</span>`);
    gpills.push(`<span class="hdr_pill ${policyTone(gs.policy)}">${escapeHTML(formatPolicy(gs.policy))}</span>`);
    if (gs.member_tags) gpills.push(`<span class="hdr_pill info">Tags: On</span>`);
  } else {
    gpills.push(`<span class="hdr_pill">○ Not linked</span>`);
  }
  gpills.push(`<button class="hdr_pill btn_pill" id="membersToggleBtn">Members (${activeMembers.length}) ▾</button>`);
  if (membersPopOpen) {
    gpills.push(`
      <div class="members_popover" id="membersPopover">
        <h4>Group Roster (${activeMembers.length} active)</h4>
        ${members.map(m => {
          const isBot = m.user_id === state.telegram.bot_user.id;
          const label = isBot ? "ImSub (Bot)" : userName(m.user_id);
          const tag = m.tag ? `<span class="tag_pill">${escapeHTML(m.tag)}</span>` : "";
          return `<div class="member_pop_row">
            <span>${escapeHTML(label)} ${tag}</span>
            <span class="status_pill">${escapeHTML(m.status)}</span>
          </div>`;
        }).join("")}
      </div>`);
  }
  rightEl.innerHTML = gpills.join("");
  document.getElementById("membersToggleBtn").onclick = ev => {
    ev.stopPropagation();
    simOpen = false;
    membersPopOpen = !membersPopOpen;
    renderTopbar();
    renderChatStage();
  };
  const memPop = document.getElementById("membersPopover");
  if (memPop) memPop.onclick = ev => ev.stopPropagation();

  kbBar.classList.add("hidden");

  // Ephemeral viewer perspective selector
  const ephRecipients = [...new Set(rawMsgs.filter(m => m.ephemeral_user_id > 0).map(m => m.ephemeral_user_id))];
  const hasEphemeral = ephRecipients.length > 0;
  ephBar.classList.toggle("hidden", !hasEphemeral && groupViewFilter === "all");

  const filterBtns = [
    { key: "public", label: "Public (Everyone)" },
    { key: "all", label: "All Messages" },
    ...ephRecipients.map(uid => ({
      key: String(uid),
      label: adminIDs.has(uid) ? `${userName(uid)} (Admin)` : `${userName(uid)}'s view`
    }))
  ];
  if (!filterBtns.some(b => b.key === groupViewFilter)) groupViewFilter = "all";

  let filtered = rawMsgs;
  if (groupViewFilter === "public") {
    filtered = rawMsgs.filter(m => !m.ephemeral_user_id);
  } else if (groupViewFilter !== "all") {
    const targetUID = Number(groupViewFilter);
    filtered = rawMsgs.filter(m => !m.ephemeral_user_id || m.ephemeral_user_id === targetUID);
  }
  const hiddenCount = rawMsgs.length - filtered.length;

  if (hasEphemeral) {
    ephBar.classList.remove("hidden");
    ephBar.innerHTML = `
      <strong>View as:</strong>
      <div class="seg_group">
        ${filterBtns.map(b => `<button class="seg_btn ${groupViewFilter === b.key ? "active" : ""}" data-filter="${escapeHTML(b.key)}">${escapeHTML(b.label)}</button>`).join("")}
      </div>
      ${hiddenCount > 0 ? `<span class="hidden_note">${hiddenCount} private ephemeral ${hiddenCount === 1 ? "notice" : "notices"} hidden from this view</span>` : ""}`;
    ephBar.querySelectorAll("[data-filter]").forEach(btn => {
      btn.onclick = () => { groupViewFilter = btn.dataset.filter; renderChatStage(); };
    });
  }

  // Group sender selector + authentic group commands ONLY
  const prevSender = Number(senderSel.value || 100);
  senderSel.innerHTML = humanUsers().map(u => `<option value="${u.id}">As ${escapeHTML(u.first_name)}</option>`).join("");
  senderSel.value = humanUsers().some(u => u.id === prevSender) ? String(prevSender) : "100";
  senderSel.classList.remove("hidden");
  inputEl.placeholder = `Message ${chat.title}...`;

  actionsBar.innerHTML = `
    <span class="cmd_label">Group commands</span>
    <button class="cmd_chip" data-grp="/linkgroup">/linkgroup</button>
    <button class="cmd_chip" data-grp="/unlinkgroup">/unlinkgroup</button>`;
  actionsBar.querySelectorAll("[data-grp]").forEach(btn => {
    btn.onclick = async () => {
      const sender = Number(senderSel.value || 100);
      const next = await api("/api/message", { user_id: sender, chat_id: chat.id, text: btn.dataset.grp });
      applyStateUpdate(next);
    };
  });

  renderBubbles(filtered, chat.id, Number(senderSel.value || 100), hiddenCount, adminIDs);
}

function renderInlineButton(m, chatID, b) {
  const iconSVG = b.icon_custom_emoji_id ? (BUTTON_ICONS[b.icon_custom_emoji_id] || "") : "";
  const corner = (b.kind === "url" || b.kind === "webapp")
    ? `<span class="tg_btn_corner">${ICON_URL_CORNER}</span>`
    : (b.kind === "copy" ? `<span class="tg_btn_corner">${ICON_COPY_CORNER}</span>` : "");
  return `
    <a href="#" class="tg_btn sim_btn ${escapeHTML(b.style || "")} ${b.kind === "disabled" ? "disabled" : ""}"
       data-msg="${m.id}" data-chat="${chatID}" data-ephemeral-user="${m.ephemeral_user_id || 0}"
       data-kind="${escapeHTML(b.kind)}" data-target="${escapeHTML(b.target || "")}">
      ${iconSVG}<span>${escapeHTML(b.text)}</span>${corner}
    </a>`;
}

function renderBubbles(msgs, chatID, actorID, hiddenEphemeralCount, adminIDs) {
  const container = document.getElementById("chatTimeline");
  const prevMaxID = lastRenderedMaxID.get(chatID) || 0;

  if (!msgs.length) {
    // Playground Welcome Card in Alice's empty DM
    if (state.scenario === "playground" && chatID === 100) {
      container.innerHTML = `
        <div class="welcome_card">
          <h2>Welcome to ImSub Interactive Preview</h2>
          <p>Everything here runs the real ImSub bot against an in-memory Telegram, Twitch &amp; Redis sandbox. Start from scratch as <b>Alice</b>, or jump into a ready-made scenario:</p>
          <div class="welcome_cta_row">
            <button class="btn primary" id="welcomeStartCreatorBtn">Send /creator as Alice →</button>
            <button class="btn" id="welcomeOpenBobBtn">Switch to Bob's DM</button>
          </div>
          <div class="welcome_divider">Or explore a ready-made walkthrough</div>
          <div class="demo_cards">
            <button class="demo_card" data-demo="ephemeral-join-notices">
              <strong>Private Join Notices</strong>
              <span>Zero public spam across all 3 group policies</span>
            </button>
            <button class="demo_card" data-demo="request-chat-link">
              <strong>Link Group in DM</strong>
              <span>Native Telegram group picker without group commands</span>
            </button>
            <button class="demo_card" data-demo="subend-grace-24h">
              <strong>24h Sub Grace</strong>
              <span>Grace warning, clock jump &amp; automatic removal</span>
            </button>
          </div>
        </div>`;
      document.getElementById("welcomeStartCreatorBtn").onclick = async () => {
        const next = await api("/api/message", { user_id: 100, chat_id: 100, text: "/creator" });
        applyStateUpdate(next);
      };
      document.getElementById("welcomeOpenBobBtn").onclick = () => openChat("dm", 200);
      container.querySelectorAll("[data-demo]").forEach(btn => {
        btn.onclick = () => loadPreset(btn.dataset.demo);
      });
      return;
    }

    if (chatID < 0 && hiddenEphemeralCount > 0) {
      container.innerHTML = `
        <div class="empty_chat">
          <strong>Zero public messages in this group</strong>
          ${hiddenEphemeralCount} private ephemeral ${hiddenEphemeralCount === 1 ? "notice was" : "notices were"} shown only to the joining member &amp; group admins. Switch <b>View as</b> above to inspect each person's perspective.
          <div class="empty_chat_actions">
            <button class="btn sm primary" id="emptyShowAllBtn">Inspect all private notices</button>
          </div>
        </div>`;
      document.getElementById("emptyShowAllBtn").onclick = () => {
        groupViewFilter = "all";
        renderChatStage();
      };
      return;
    }

    if (chatID < 0) {
      const gs = summaryGroup(chatID);
      container.innerHTML = `
        <div class="empty_chat">
          <strong>No messages in ${escapeHTML(groupTitle(chatID))} yet</strong>
          ${gs?.linked
            ? "ImSub keeps this group clean with zero public setup spam. Use <b>⚡ Simulate</b> in the top bar to test an unverified member joining."
            : "This group isn't linked yet. Link it privately from Alice's DM or run <code>/linkgroup</code> below."}
          <div class="empty_chat_actions">
            ${gs?.linked
              ? `<button class="btn sm primary" id="emptySimJoinBtn">Simulate Dave joining unverified</button>`
              : `<button class="btn sm primary" id="emptyGoAliceBtn">Open Alice's DM →</button>`}
          </div>
        </div>`;
      const simBtn = document.getElementById("emptySimJoinBtn");
      if (simBtn) {
        simBtn.onclick = async () => {
          const next = await api("/api/group/join", { chat_id: chatID, user_id: 400 });
          applyStateUpdate(next, "Dave joined " + groupTitle(chatID) + " unverified");
        };
      }
      const goAlice = document.getElementById("emptyGoAliceBtn");
      if (goAlice) goAlice.onclick = () => openChat("dm", 100);
      return;
    }

    const defaultCmd = chatID === 100 ? "/creator" : "/start";
    container.innerHTML = `
      <div class="empty_chat">
        <strong>No messages with ${escapeHTML(userName(chatID))} yet</strong>
        Start a conversation with ImSub using <code>${defaultCmd}</code> below.
        <div class="empty_chat_actions">
          <button class="btn sm primary" id="emptySendCmdBtn">Send ${defaultCmd} as ${escapeHTML(userName(chatID))}</button>
        </div>
      </div>`;
    document.getElementById("emptySendCmdBtn").onclick = async () => {
      const next = await api("/api/message", { user_id: chatID, chat_id: chatID, text: defaultCmd });
      applyStateUpdate(next);
    };
    return;
  }

  const pieces = [];
  for (let i = 0; i < msgs.length; i++) {
    const m = msgs[i];
    if (i > 0) {
      const jump = formatTimeJump(msgs[i - 1].created_at, m.created_at);
      if (jump) {
        pieces.push(`<div class="timeline_divider">${escapeHTML(jump)}</div>`);
      }
    }

    const isEph = m.ephemeral_user_id > 0;
    const isAdminRecipient = isEph && adminIDs && adminIDs.has(m.ephemeral_user_id);
    const ephLabel = isAdminRecipient
      ? `Only visible to ${userName(m.ephemeral_user_id)} · Admin`
      : `Only visible to ${userName(m.ephemeral_user_id)}`;

    const pills = [
      isEph ? `<span class="pill eph">${ICON_EYE_LOCK}${escapeHTML(ephLabel)}</span>` : "",
      m.thread_id ? `<span class="pill topic">Topic #${m.thread_id}</span>` : "",
      m.deleted ? `<span class="pill">deleted</span>` : ""
    ].filter(Boolean).join("");

    const docHTML = m.document_name ? `
      <details class="doc_box">
        <summary>📎 ${escapeHTML(m.document_name)}</summary>
        <pre>${escapeHTML(m.document_body)}</pre>
      </details>` : "";

    const btnsHTML = (m.buttons && m.buttons.length) ? `
      <div class="tg_kb">
        ${m.buttons.map(row => `<div class="tg_kb_row">${row.map(b => renderInlineButton(m, chatID, b)).join("")}</div>`).join("")}
      </div>` : "";

    const isNew = prevMaxID > 0 && m.id > prevMaxID;
    const timeStr = formatTimeHHMM(m.created_at);
    const footMeta = [
      m.edited ? "edited" : "",
      timeStr,
      !m.is_bot ? "✓✓" : ""
    ].filter(Boolean).join(" · ");

    pieces.push(`
      <div class="bubble_row ${m.is_bot ? "is_bot" : "is_user"} ${m.deleted ? "is_deleted" : ""} ${isNew ? "is_new" : ""}">
        <div class="bubble ${isEph ? "is_ephemeral" : ""}">
          <div class="bubble_head">
            <span>${escapeHTML(m.from_name)}</span>
            ${pills}
          </div>
          <div class="bubble_text">${m.is_bot ? (m.text || "") : escapeHTML(m.text || "")}</div>
          ${docHTML}
          <div class="bubble_foot">${escapeHTML(footMeta)}</div>
        </div>
        ${btnsHTML}
      </div>`);
  }

  container.innerHTML = pieces.join("");

  // Intercept tg://user?id=... mentions so clicking them jumps directly to that user's DM!
  container.querySelectorAll('.bubble_text a[href^="tg://user?id="]').forEach(a => {
    const rawID = a.getAttribute("href").slice("tg://user?id=".length);
    const uid = Number(rawID);
    a.classList.add("tg_mention");
    if (uid && userByID(uid)) {
      a.title = `Open ${userName(uid)}'s DM`;
      a.onclick = ev => {
        ev.preventDefault();
        openChat("dm", uid);
        showToast(`Opened ${userName(uid)}'s DM`);
      };
    }
  });

  // Inline keyboard clicks
  container.querySelectorAll(".sim_btn").forEach(a => {
    a.onclick = async ev => {
      ev.preventDefault();
      const kind = a.dataset.kind;
      const target = a.dataset.target;
      const msgID = Number(a.dataset.msg);
      const cid = Number(a.dataset.chat);
      if (kind === "disabled") return;
      if (kind === "copy") {
        navigator.clipboard?.writeText(target);
        showToast("Copied link to clipboard");
        return;
      }
      if (kind === "callback") {
        const clicker = cid < 0 ? Number(document.getElementById("groupSenderSelect").value || 100) : actorID;
        const next = await api("/api/callback", { user_id: clicker, chat_id: cid, message_id: msgID, data: target });
        const lastAck = (next.telegram.callback_answers || []).slice(-1)[0];
        const toast = (lastAck && lastAck.text) ? ((lastAck.show_alert ? "Alert: " : "") + lastAck.text) : "";
        applyStateUpdate(next, toast);
        return;
      }
      if (kind === "webapp") {
        let openURL = target;
        if (state.public_url && target.startsWith(state.public_url + "/")) {
          openURL = target.slice(state.public_url.length);
        }
        window.open(openURL, "_blank", "noopener");
        showToast("Opened Creator Settings Mini App (in Telegram this opens in-app with signed initData)");
        return;
      }
      if (kind === "url") {
        const oauthPrefix = state.public_url + "/auth/start/";
        if (target.startsWith(oauthPrefix)) {
          openOAuthModal(decodeURIComponent(target.slice(oauthPrefix.length)));
          return;
        }
        const botUsername = state.telegram?.bot_user?.username || "";
        const deepLinkPrefix = botUsername ? `https://t.me/${botUsername}?start=` : "";
        if (deepLinkPrefix && target.startsWith(deepLinkPrefix)) {
          const payload = decodeURIComponent(target.slice(deepLinkPrefix.length));
          const ephUID = Number(a.dataset.ephemeralUser || 0);
          const clicker = ephUID > 0
            ? ephUID
            : (cid < 0 ? Number(document.getElementById("groupSenderSelect").value || 100) : actorID);
          openChat("dm", clicker);
          const next = await api("/api/message", { user_id: clicker, chat_id: clicker, text: "/start " + payload });
          applyStateUpdate(next, `Switched to ${userName(clicker)}'s DM`);
          return;
        }
        if (target.startsWith("https://t.me/+sandbox_")) {
          const joiner = activeChat.kind === "dm" ? activeChat.id : Number(document.getElementById("groupSenderSelect").value || 200);
          const next = await api("/api/invite", { user_id: joiner, invite_url: target });
          const inv = (state.telegram.invite_links || []).find(l => l.url === target);
          const jumpGrp = inv ? { kind: "group", id: inv.chat_id, label: `Open ${groupTitle(inv.chat_id)} →` } : null;
          applyStateUpdate(next);
          showToast(`${userName(joiner)} joined via invite link`, { jump: jumpGrp });
          return;
        }
        window.open(target, "_blank", "noopener");
      }
    };
  });

  container.scrollTop = container.scrollHeight;
}

// --- Dev Tools Drawer (Hidden by Default) ---

function renderDevDrawer() {
  if (!devOpen) return;
  const body = document.getElementById("devBody");
  document.getElementById("devTabs").querySelectorAll("button").forEach(b => {
    b.classList.toggle("active", b.dataset.tab === devTab);
  });

  if (devTab === "events") {
    const twUsers = state.twitch.users || [];
    const userOpts = twUsers.map(u => `<option value="${escapeHTML(u.id)}">${escapeHTML(u.display_name)} (${escapeHTML(u.id)})</option>`).join("");
    body.innerHTML = `
      <div class="card">
        <h4>Send Signed EventSub Webhook</h4>
        <div class="kv_row">
          <select id="esType" style="width:100%">
            <option value="channel.subscribe">channel.subscribe</option>
            <option value="channel.subscription.end">channel.subscription.end</option>
            <option value="channel.ban">channel.ban (permanent)</option>
            <option value="channel.ban.timeout">channel.ban (timeout — ignored)</option>
            <option value="channel.unban">channel.unban</option>
            <option value="user.authorization.revoke">user.authorization.revoke</option>
          </select>
        </div>
        <div class="kv_row">
          <label>Broadcaster <select id="esBroadcaster">${userOpts}</select></label>
          <label>User <select id="esUser">${userOpts}</select></label>
        </div>
        <div class="kv_row">
          <label class="chk"><input type="checkbox" id="esMutateTruth" checked> Update Twitch truth</label>
          <div>
            <button class="btn primary sm" id="sendEsBtn">Send</button>
            <button class="btn sm" id="replayEsBtn" ${state.has_last_event ? "" : "disabled"}>Replay</button>
          </div>
        </div>
      </div>
      <div class="card">
        <h4>Silent Twitch State (Missed Webhooks)</h4>
        <div class="kv_row">
          <select id="truthBroadcaster">${userOpts}</select>
          <select id="truthUser">${userOpts}</select>
        </div>
        <div class="kv_row">
          <div>
            <button class="btn sm" id="truthSubOn">+Sub</button>
            <button class="btn sm" id="truthSubOff">-Sub</button>
            <button class="btn sm danger" id="truthBanOn">+Ban</button>
            <button class="btn sm" id="truthBanOff">-Ban</button>
          </div>
          <div>
            <button class="btn sm" id="tokExpire">Expire Tok</button>
            <button class="btn sm danger" id="tokRevoke">Revoke Tok</button>
          </div>
        </div>
        <div class="mono" style="margin-top:6px">
          <div><strong>Subs:</strong> ${escapeHTML(JSON.stringify(state.twitch.subscribers || {}))}</div>
          <div><strong>Bans:</strong> ${escapeHTML(JSON.stringify(state.twitch.bans || {}))}</div>
        </div>
      </div>
      <div class="card">
        <h4>Active EventSubs (${(state.twitch.eventsubs || []).length})</h4>
        <div class="mono">${(state.twitch.eventsubs || []).map(s => `<div>${escapeHTML(s.Type || s.type)} (${escapeHTML(s.BroadcasterID || s.broadcaster_id || "app")})</div>`).join("") || "none"}</div>
      </div>`;
    if (twUsers.length > 1) {
      document.getElementById("esUser").value = twUsers[1].id;
      document.getElementById("truthUser").value = twUsers[1].id;
    }
    document.getElementById("sendEsBtn").onclick = async () => {
      let typ = document.getElementById("esType").value;
      let isPerm = true;
      if (typ === "channel.ban.timeout") { typ = "channel.ban"; isPerm = false; }
      const resp = await api("/api/eventsub", {
        subscription_type: typ,
        broadcaster_user_id: document.getElementById("esBroadcaster").value,
        user_id: document.getElementById("esUser").value,
        is_permanent: isPerm,
        mutate_twitch_truth: document.getElementById("esMutateTruth").checked
      });
      applyStateUpdate(resp.state, `EventSub HTTP ${resp.http.status}`);
    };
    document.getElementById("replayEsBtn").onclick = async () => {
      const resp = await api("/api/eventsub/replay", {});
      applyStateUpdate(resp.state, `Replay HTTP ${resp.http.status}`);
    };
    const mutateTruth = (kind, enabled) => async () => {
      const next = await api("/api/twitch/truth", {
        kind,
        broadcaster_id: document.getElementById("truthBroadcaster").value,
        user_id: document.getElementById("truthUser").value,
        enabled
      });
      applyStateUpdate(next, `Updated Twitch truth (${kind}=${enabled})`);
    };
    document.getElementById("truthSubOn").onclick = mutateTruth("sub", true);
    document.getElementById("truthSubOff").onclick = mutateTruth("sub", false);
    document.getElementById("truthBanOn").onclick = mutateTruth("ban", true);
    document.getElementById("truthBanOff").onclick = mutateTruth("ban", false);
    document.getElementById("tokExpire").onclick = async () => {
      const next = await api("/api/twitch/tokens", { action: "expire", user_id: document.getElementById("truthBroadcaster").value });
      applyStateUpdate(next, "Expired creator access token");
    };
    document.getElementById("tokRevoke").onclick = async () => {
      const next = await api("/api/twitch/tokens", { action: "revoke", user_id: document.getElementById("truthBroadcaster").value });
      applyStateUpdate(next, "Revoked creator tokens");
    };
    return;
  }

  if (devTab === "time") {
    const hasGrace = (state.summary?.pending_grace || []).length > 0;
    body.innerHTML = `
      <div class="card">
        <h4>Virtual Clock</h4>
        <div class="kv_row">
          <button class="btn sm" data-adv="15m">+15m</button>
          <button class="btn sm" data-adv="1h">+1h</button>
          <button class="btn sm" data-adv="24h">+24h</button>
          <button class="btn sm" data-adv="168h">+7d</button>
          <button class="btn sm warn" id="devJumpGraceBtn" ${hasGrace ? "" : "disabled"}>Jump Grace Due</button>
        </div>
        <label class="chk" style="margin-top:6px"><input type="checkbox" id="devRunElapsedChk" checked> Also run elapsed background jobs</label>
      </div>
      <div class="card">
        <h4>Background Jobs</h4>
        ${(state.jobs || []).map(j => `
          <div class="kv_row">
            <span class="mono">${escapeHTML(j.Name)}</span>
            <button class="btn sm" data-job="${escapeHTML(j.Name)}">Run</button>
          </div>`).join("")}
      </div>`;
    body.querySelectorAll("[data-adv]").forEach(btn => {
      btn.onclick = async () => {
        const next = await api("/api/clock/advance", {
          duration: btn.dataset.adv,
          run_elapsed_jobs: document.getElementById("devRunElapsedChk").checked
        });
        applyStateUpdate(next, "Advanced clock by " + btn.dataset.adv);
      };
    });
    document.getElementById("devJumpGraceBtn").onclick = async () => {
      const next = await api("/api/clock/jump-grace", {});
      applyStateUpdate(next, "Grace deadline expired and removal job ran");
    };
    body.querySelectorAll("[data-job]").forEach(btn => {
      btn.onclick = async () => {
        const next = await api("/api/job/run", { name: btn.dataset.job });
        applyStateUpdate(next, "Ran job: " + btn.dataset.job);
      };
    });
    return;
  }

  if (devTab === "group") {
    const groups = groupChats();
    const targetGroup = activeChat.kind === "group" ? activeChat.id : (groups[0]?.id || -1001);
    const members = (state.telegram.members && state.telegram.members[String(targetGroup)]) || [];
    const botMem = members.find(m => m.user_id === state.telegram.bot_user.id) || { status: "left" };
    const botActive = botMem.status === "administrator" || botMem.status === "creator";
    const groupOpts = groups.map(c => `<option value="${c.id}" ${c.id === targetGroup ? "selected" : ""}>${escapeHTML(c.title)}</option>`).join("");
    const userOpts = humanUsers().map(u => `<option value="${u.id}">${escapeHTML(u.first_name)}</option>`).join("");
    const snapOpts = (state.snapshots || []).map(n => `<option value="${escapeHTML(n)}">${escapeHTML(n)}</option>`).join("") || `<option value="">(none)</option>`;

    body.innerHTML = `
      <div class="card">
        <h4>Bot Admin Rights</h4>
        <div class="kv_row"><select id="devGrpSel" style="width:100%">${groupOpts}</select></div>
        <div class="kv_row">
          <label class="chk"><input type="checkbox" id="botInviteChk" ${botMem.can_invite_users ? "checked" : ""}> Invite</label>
          <label class="chk"><input type="checkbox" id="botRestrictChk" ${botMem.can_restrict_members ? "checked" : ""}> Restrict</label>
          <label class="chk"><input type="checkbox" id="botTagsChk" ${botMem.can_manage_tags ? "checked" : ""}> Tags</label>
        </div>
        <div class="kv_row">
          <button class="btn sm primary" id="applyBotRightsBtn">Apply Rights</button>
          <button class="btn sm danger" id="removeBotBtn">${botActive ? "Remove Bot" : "Add Bot"}</button>
        </div>
      </div>
      <div class="card">
        <h4>Members &amp; Direct Join</h4>
        <div class="kv_row">
          <select id="directJoinSel">${userOpts}</select>
          <button class="btn sm" id="directJoinBtn">Direct Join</button>
        </div>
        ${members.map(m => {
          const leaveBtn = (m.status !== "left" && m.status !== "kicked" && m.user_id !== state.telegram.bot_user.id)
            ? `<button class="btn sm" data-leave="${m.user_id}">Leave</button>` : "";
          const tag = m.tag ? `<span class="tag_pill">${escapeHTML(m.tag)}</span>` : "";
          return `<div class="kv_row"><span>${escapeHTML(userName(m.user_id))} <span class="status_pill">${escapeHTML(m.status)}</span> ${tag}</span>${leaveBtn}</div>`;
        }).join("")}
      </div>
      <div class="card">
        <h4>Snapshots &amp; Display</h4>
        <div class="kv_row">
          <input id="snapNameInput" class="input" placeholder="snapshot name" style="flex:1">
          <button class="btn sm" id="saveSnapBtn">Save</button>
        </div>
        <div class="kv_row">
          <select id="snapSelect" style="flex:1">${snapOpts}</select>
          <button class="btn sm" id="restoreSnapBtn">Restore</button>
        </div>
        <label class="chk" style="margin-top:6px"><input type="checkbox" id="showDeletedChk" ${showDeleted ? "checked" : ""}> Show deleted messages</label>
      </div>`;

    document.getElementById("devGrpSel").onchange = e => openChat("group", Number(e.target.value));
    document.getElementById("applyBotRightsBtn").onclick = async () => {
      const next = await api("/api/group/bot-rights", {
        chat_id: Number(document.getElementById("devGrpSel").value),
        status: "administrator",
        can_invite_users: document.getElementById("botInviteChk").checked,
        can_restrict_members: document.getElementById("botRestrictChk").checked,
        can_manage_tags: document.getElementById("botTagsChk").checked
      });
      applyStateUpdate(next, "Updated bot admin rights");
    };
    document.getElementById("removeBotBtn").onclick = async () => {
      const next = await api("/api/group/bot-rights", {
        chat_id: Number(document.getElementById("devGrpSel").value),
        status: botActive ? "left" : "administrator",
        can_invite_users: !botActive,
        can_restrict_members: !botActive,
        can_manage_tags: !botActive
      });
      applyStateUpdate(next, botActive ? "Removed bot from group" : "Added bot back as admin");
    };
    document.getElementById("directJoinBtn").onclick = async () => {
      const next = await api("/api/group/join", {
        chat_id: Number(document.getElementById("devGrpSel").value),
        user_id: Number(document.getElementById("directJoinSel").value)
      });
      applyStateUpdate(next, "Simulated direct group join");
    };
    body.querySelectorAll("[data-leave]").forEach(btn => {
      btn.onclick = async () => {
        const next = await api("/api/group/leave", {
          chat_id: Number(document.getElementById("devGrpSel").value),
          user_id: Number(btn.dataset.leave)
        });
        applyStateUpdate(next);
      };
    });
    document.getElementById("saveSnapBtn").onclick = async () => {
      state = await api("/api/snapshot/save", { name: document.getElementById("snapNameInput").value });
      showToast("Snapshot saved");
      renderAll();
    };
    document.getElementById("restoreSnapBtn").onclick = async () => {
      const name = document.getElementById("snapSelect").value;
      if (!name) return;
      state = await api("/api/snapshot/restore", { name });
      snapshotBaselineCounts();
      showToast("Restored snapshot: " + name);
      renderAll();
    };
    document.getElementById("showDeletedChk").onchange = e => {
      showDeleted = e.target.checked;
      renderAll();
    };
    return;
  }

  if (devTab === "redis") {
    const groups = {};
    for (const k of state.redis_keys || []) (groups[k.group] ||= []).push(k);
    body.innerHTML = Object.entries(groups).map(([grp, list]) => `
      <div class="card">
        <h4>${escapeHTML(grp)} (${list.length})</h4>
        ${list.map(k => `
          <div class="mono" style="margin-bottom:6px">
            <strong>${escapeHTML(k.key)}</strong> <span class="status_pill">${escapeHTML(k.type)}</span>
            <div class="muted">${escapeHTML(k.value)}</div>
          </div>`).join("")}
      </div>`).join("") || `<p class="muted">Redis empty.</p>`;
    return;
  }

  const calls = (state.telegram.api_calls || []).slice().reverse().slice(0, 50);
  const evts = (state.events || []).slice().reverse().slice(0, 35);
  body.innerHTML = `
    <div class="card">
      <h4>Telegram API Calls (latest ${calls.length})</h4>
      <div class="mono">${calls.map(c => `
        <div class="${c.unknown ? "api_unknown" : (c.ok ? "" : "api_err")}">
          #${c.seq} <strong>${escapeHTML(c.method)}</strong> ${escapeHTML(c.summary)} ${c.error ? "ERR: " + escapeHTML(c.error) : ""}
        </div>`).join("") || "none"}</div>
    </div>
    <div class="card">
      <h4>Domain Events (latest ${evts.length})</h4>
      <div class="mono">${evts.map(e => `<div>#${e.seq} <strong>${escapeHTML(e.name)}</strong> ${escapeHTML(e.outcome || "")}</div>`).join("") || "none"}</div>
    </div>`;
}

// --- Smart OAuth & Native Group Picker Modals ---

function openOAuthModal(oauthState) {
  pendingOAuthState = oauthState;
  const info = (state.summary?.pending_oauth || []).find(o => o.state === oauthState);
  pendingOAuthMode = info?.mode || (activeChat.id === 100 ? "creator" : "viewer");
  const ownerTGID = info?.telegram_user_id || (activeChat.kind === "dm" ? activeChat.id : 100);

  const isCreator = pendingOAuthMode === "creator";
  document.getElementById("oauthModalTitle").textContent = isCreator
    ? "Connect Creator Twitch Account"
    : "Connect Viewer Twitch Account";
  document.getElementById("oauthModalDesc").textContent = isCreator
    ? `Approve creator permissions for ${userName(ownerTGID)} so ImSub can sync subscribers & bans.`
    : `Link a Twitch account for ${userName(ownerTGID)} so ImSub can verify subscriptions.`;
  document.getElementById("oauthScopesFieldset").classList.toggle("hidden", !isCreator);
  document.getElementById("oauthStateCode").textContent = oauthState;

  const twUsers = state.twitch.users || [];
  const defaultTW = userMeta(ownerTGID).defaultTwitch || twUsers[0]?.id || "";
  const sel = document.getElementById("oauthUserSelect");
  sel.innerHTML = twUsers.map(u =>
    `<option value="${escapeHTML(u.id)}" ${u.id === defaultTW ? "selected" : ""}>${escapeHTML(u.display_name)} (@${escapeHTML(u.login)})</option>`
  ).join("");

  document.getElementById("oauthLaunchFrame").src = "/auth/start/" + encodeURIComponent(oauthState);
  document.getElementById("oauthModal").showModal();
}

function openShareChatModal(reqID) {
  pendingShareReqID = reqID;
  const groups = groupChats();
  const sel = document.getElementById("shareChatSelect");
  const firstUnlinked = groups.find(c => !summaryGroup(c.id)?.linked) || groups[0];
  sel.innerHTML = groups.map(c => {
    const linked = summaryGroup(c.id)?.linked;
    const status = linked ? "already linked" : "not linked";
    return `<option value="${c.id}" ${firstUnlinked && c.id === firstUnlinked.id ? "selected" : ""}>${escapeHTML(c.title)} (${status})</option>`;
  }).join("");
  document.getElementById("shareChatModal").showModal();
}

function populatePresetDropdown() {
  const sel = document.getElementById("presetSelect");
  const byID = new Map(presets.map(p => [p.id, p]));
  const used = new Set();
  const groupsHTML = SCENARIO_GROUPS.map(g => {
    const opts = g.ids.map(id => byID.get(id)).filter(Boolean).map(p => {
      used.add(p.id);
      const label = SCENARIO_META[p.id]?.title || p.title;
      return `<option value="${escapeHTML(p.id)}">${escapeHTML(label)}</option>`;
    }).join("");
    return opts ? `<optgroup label="${escapeHTML(g.label)}">${opts}</optgroup>` : "";
  }).join("");
  const extra = presets.filter(p => !used.has(p.id)).map(p =>
    `<option value="${escapeHTML(p.id)}">${escapeHTML(SCENARIO_META[p.id]?.title || p.title)}</option>`
  ).join("");
  sel.innerHTML = groupsHTML + (extra ? `<optgroup label="Other">${extra}</optgroup>` : "");
  sel.value = state.scenario || "playground";
}

function renderAll() {
  if (!state) return;
  renderTopbar();
  renderSimulatePopover();
  renderStoryCard();
  renderSidebarLists();
  renderChatStage();
  renderDevDrawer();
}

async function init() {
  [presets, state] = await Promise.all([api("/api/presets"), api("/api/state")]);
  populatePresetDropdown();
  focusScenarioDefault(state.scenario || "playground");
  snapshotBaselineCounts();

  document.getElementById("presetSelect").onchange = e => loadPreset(e.target.value);
  document.getElementById("startFreshBtn").onclick = () => loadPreset("playground");
  document.getElementById("resetScenarioBtn").onclick = async () => {
    await loadPreset(state.scenario || "playground", true);
    showToast("Reset to clean starting state");
  };

  document.getElementById("simulateToggleBtn").onclick = ev => {
    ev.stopPropagation();
    simOpen = !simOpen;
    membersPopOpen = false;
    renderTopbar();
    renderSimulatePopover();
  };
  document.getElementById("simulatePopover").onclick = ev => ev.stopPropagation();

  document.getElementById("devToggleBtn").onclick = () => {
    devOpen = !devOpen;
    simOpen = false;
    renderTopbar();
    renderDevDrawer();
  };
  document.getElementById("devCloseBtn").onclick = () => {
    devOpen = false;
    renderTopbar();
  };
  document.getElementById("devTabs").querySelectorAll("button").forEach(btn => {
    btn.onclick = () => { devTab = btn.dataset.tab; renderDevDrawer(); };
  });

  document.getElementById("sidebarToggleBtn").onclick = ev => {
    ev.stopPropagation();
    document.getElementById("sidebar").classList.toggle("open");
  };

  // Close popovers on outside click or Escape
  document.addEventListener("click", () => {
    let changed = false;
    if (simOpen) { simOpen = false; changed = true; }
    if (membersPopOpen) { membersPopOpen = false; changed = true; }
    if (changed) {
      renderTopbar();
      renderChatStage();
    }
  });
  document.addEventListener("keydown", ev => {
    if (ev.key === "Escape") {
      if (simOpen || membersPopOpen || devOpen) {
        simOpen = false;
        membersPopOpen = false;
        renderTopbar();
        renderChatStage();
      }
      document.getElementById("sidebar").classList.remove("open");
    }
  });

  document.getElementById("chatComposer").onsubmit = async ev => {
    ev.preventDefault();
    const input = document.getElementById("chatInput");
    const text = input.value.trim();
    if (!text) return;
    input.value = "";
    if (activeChat.kind === "dm") {
      const next = await api("/api/message", { user_id: activeChat.id, chat_id: activeChat.id, text });
      applyStateUpdate(next);
    } else {
      const sender = Number(document.getElementById("groupSenderSelect").value || 100);
      const next = await api("/api/message", { user_id: sender, chat_id: activeChat.id, text });
      applyStateUpdate(next);
    }
  };

  document.getElementById("oauthApproveBtn").onclick = async () => {
    const scopes = pendingOAuthMode === "creator"
      ? Array.from(document.querySelectorAll("#oauthForm input[type=checkbox]:checked")).map(i => i.value)
      : [];
    const resp = await api("/api/oauth", {
      state: pendingOAuthState,
      twitch_user_id: document.getElementById("oauthUserSelect").value,
      scopes,
      deny: false
    });
    document.getElementById("oauthModal").close();
    applyStateUpdate(resp.state, "Twitch account connected");
  };
  document.getElementById("oauthDenyBtn").onclick = async () => {
    const resp = await api("/api/oauth", { state: pendingOAuthState, deny: true });
    document.getElementById("oauthModal").close();
    applyStateUpdate(resp.state, "Twitch authorization denied");
  };
  document.getElementById("shareConfirmBtn").onclick = async () => {
    const sharer = activeChat.kind === "dm" ? activeChat.id : 100;
    const grpID = Number(document.getElementById("shareChatSelect").value);
    const next = await api("/api/group/share", {
      user_id: sharer,
      request_id: pendingShareReqID,
      shared_chat_id: grpID,
      grant_manage_tags: document.getElementById("shareGrantTagsChk").checked
    });
    document.getElementById("shareChatModal").close();
    applyStateUpdate(next, `Shared ${groupTitle(grpID)} with ImSub`);
  };

  renderAll();
  const es = new EventSource("/api/events");
  es.onmessage = async () => {
    const next = await api("/api/state");
    if (next.scenario !== state?.scenario) {
      state = next;
      document.getElementById("presetSelect").value = state.scenario || "playground";
      snapshotBaselineCounts();
      renderAll();
    } else {
      state = next;
      renderAll();
    }
  };
}

init().catch(err => showToast("Init failed: " + err.message, { isErr: true }));
