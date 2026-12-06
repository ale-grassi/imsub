let state = null;
let presets = [];
let activeChat = { kind: "dm", id: 100 }; // { kind: "dm" | "group", id: number }
let groupViewFilter = "all"; // "public" | "all" | String(userID)
let devOpen = false;
let devTab = "events";
let showDeleted = false;
let pendingOAuthState = "";
let pendingShareReqID = 0;

// Human-friendly persona roles so you never have to memorize numeric IDs.
const USER_META = {
  100: { role: "Creator (Streamer)", color: "av-purple" },
  200: { role: "Twitch Subscriber", color: "av-blue" },
  300: { role: "Viewer (Italian)", color: "av-teal" },
  400: { role: "Unverified User", color: "av-orange" },
  500: { role: "Viewer", color: "av-pink" },
  777: { role: "God User (Bypass)", color: "av-green" }
};

// Organized scenario groups + default chat focus & friendly next-step hints.
const SCENARIO_GROUPS = [
  {
    label: "New Telegram UX (Phase 3)",
    ids: ["request-chat-link", "ephemeral-join-notices", "group-migration"]
  },
  {
    label: "Core Flows",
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
    label: "Edge Cases & Bugfix Demos",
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

const SCENARIO_FOCUS = {
  "request-chat-link": { kind: "dm", id: 100, filter: "all" },
  "ephemeral-join-notices": { kind: "group", id: -1001, filter: "public" },
  "group-migration": { kind: "group", id: -1000000000042, filter: "all" },
  "baseline": { kind: "dm", id: 200, filter: "all" },
  "subend-immediate": { kind: "dm", id: 200, filter: "all" },
  "subend-grace-24h": { kind: "dm", id: 200, filter: "all" },
  "resub-during-grace": { kind: "dm", id: 200, filter: "all" },
  "grace-then-start": { kind: "dm", id: 200, filter: "all" },
  "policy-grace7d": { kind: "group", id: -1001, filter: "all" },
  "policy-switch-to-kick": { kind: "dm", id: 100, filter: "all" },
  "missed-subend-webhook": { kind: "dm", id: 200, filter: "all" },
  "creator-revoke-and-reconnect": { kind: "dm", id: 100, filter: "all" },
  "multi-group-unlink-one": { kind: "dm", id: 100, filter: "all" },
  "reset-viewer-and-creator": { kind: "dm", id: 100, filter: "all" },
  "blocklist": { kind: "group", id: -1001, filter: "all" },
  "displaced-twitch-account": { kind: "dm", id: 500, filter: "all" },
  "bot-rights-and-removal": { kind: "dm", id: 100, filter: "all" },
  "god-user-and-forum-link": { kind: "dm", id: 777, filter: "all" },
  "bootstrap-kick-policy": { kind: "group", id: -1001, filter: "all" }
};

function showToast(msg, isErr) {
  const el = document.getElementById("toastBar");
  el.textContent = msg;
  el.classList.toggle("error", !!isErr);
  el.classList.remove("hidden");
  clearTimeout(window.__toastTimer);
  window.__toastTimer = setTimeout(() => el.classList.add("hidden"), 4000);
}

async function api(path, body) {
  const opts = body !== undefined
    ? { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) }
    : { method: "GET" };
  const res = await fetch(path, opts);
  const data = await res.json();
  if (!res.ok) {
    showToast(data.error || ("HTTP " + res.status), true);
    throw new Error(data.error || res.status);
  }
  return data;
}

function escapeHTML(str) {
  return String(str || "").replace(/[&<>"']/g, c => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", "\"": "&quot;", "'": "&#39;" }[c]));
}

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
  return USER_META[id] || { role: "Telegram User", color: "av-slate" };
}

function visibleMessagesForChat(chatID) {
  const all = (state?.telegram?.messages && state.telegram.messages[String(chatID)]) || [];
  return showDeleted ? all : all.filter(m => !m.deleted);
}

function focusScenarioDefault(presetID) {
  const f = SCENARIO_FOCUS[presetID];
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

async function loadPreset(id) {
  state = await api("/api/preset", { id });
  document.getElementById("presetSelect").value = id;
  focusScenarioDefault(id);
  renderAll();
}

function renderTopbar() {
  const d = new Date(state.now);
  document.getElementById("clockPill").textContent = d.toISOString().slice(0, 16).replace("T", " ") + " UTC";
  const btn = document.getElementById("devToggleBtn");
  btn.classList.toggle("active", devOpen);
  btn.setAttribute("aria-expanded", String(devOpen));
  document.getElementById("devDrawer").classList.toggle("hidden", !devOpen);
}

function renderStoryCard() {
  const cur = presets.find(p => p.id === state.scenario);
  const el = document.getElementById("storyCard");
  if (!cur) {
    el.innerHTML = `<p class="muted">Custom sandbox state.</p>`;
    return;
  }
  const hints = [];
  if (cur.id === "ephemeral-join-notices") {
    hints.push(`<button class="hint_btn" data-hint="view-public">See Public view (0 msgs)</button>`);
    hints.push(`<button class="hint_btn" data-hint="view-admin">See Admin (Alice)</button>`);
    hints.push(`<button class="hint_btn" data-hint="view-dave">See Dave's notice</button>`);
  } else if (cur.id === "request-chat-link") {
    hints.push(`<button class="hint_btn" data-hint="open-dm-100">Alice's DM</button>`);
    hints.push(`<button class="hint_btn" data-hint="open-group--1001">Check VIP Lounge (0 posts!)</button>`);
  } else if (cur.id === "baseline") {
    hints.push(`<button class="hint_btn" data-hint="open-dm-100">Creator view (Alice)</button>`);
    hints.push(`<button class="hint_btn" data-hint="open-dm-200">Viewer view (Bob)</button>`);
    hints.push(`<button class="hint_btn" data-hint="open-group--1001">Open VIP Lounge</button>`);
  } else {
    hints.push(`<button class="hint_btn" data-hint="open-dm-100">Alice (Creator)</button>`);
    hints.push(`<button class="hint_btn" data-hint="open-dm-200">Bob (Viewer)</button>`);
    if (groupChats()[0]) {
      hints.push(`<button class="hint_btn" data-hint="open-group-${groupChats()[0].id}">${escapeHTML(groupChats()[0].title)}</button>`);
    }
  }
  el.innerHTML = `<div>${escapeHTML(cur.description)}</div><div class="story_hint">${hints.join("")}</div>`;
  el.querySelectorAll("[data-hint]").forEach(b => {
    b.onclick = () => {
      const h = b.dataset.hint;
      if (h === "view-public") { activeChat = { kind: "group", id: -1001 }; groupViewFilter = "public"; }
      else if (h === "view-admin") { activeChat = { kind: "group", id: -1001 }; groupViewFilter = "100"; }
      else if (h === "view-dave") { activeChat = { kind: "group", id: -1001 }; groupViewFilter = "400"; }
      else if (h.startsWith("open-dm-")) { activeChat = { kind: "dm", id: Number(h.slice(8)) }; }
      else if (h.startsWith("open-group-")) { activeChat = { kind: "group", id: Number(h.slice(11)) }; }
      renderAll();
    };
  });
}

function renderSidebarLists() {
  const users = humanUsers();
  const dmList = document.getElementById("dmChatList");
  dmList.innerHTML = users.map(u => {
    const meta = userMeta(u.id);
    const count = visibleMessagesForChat(u.id).length;
    const isActive = activeChat.kind === "dm" && activeChat.id === u.id;
    return `
      <button class="chat_item ${isActive ? "active" : ""}" data-kind="dm" data-id="${u.id}">
        <div class="avatar ${meta.color}">${escapeHTML((u.first_name || "?")[0])}</div>
        <div class="chat_item_body">
          <div class="chat_item_top">
            <span class="chat_item_name">${escapeHTML(u.first_name)}</span>
            ${count > 0 ? `<span class="count_badge">${count}</span>` : ""}
          </div>
          <div class="chat_item_sub">${escapeHTML(meta.role)}</div>
        </div>
      </button>`;
  }).join("");

  const groups = groupChats();
  const grpList = document.getElementById("groupChatList");
  grpList.innerHTML = groups.map(c => {
    const members = (state.telegram.members && state.telegram.members[String(c.id)]) || [];
    const activeCount = members.filter(m => m.status !== "left" && m.status !== "kicked").length;
    const msgs = visibleMessagesForChat(c.id);
    const ephCount = msgs.filter(m => m.ephemeral_user_id > 0).length;
    const pubCount = msgs.length - ephCount;
    const subParts = [`${activeCount} members`];
    if (c.is_forum) subParts.push("Forum");
    if (pubCount === 0 && ephCount > 0) subParts.push(`${ephCount} private`);
    else if (msgs.length > 0) subParts.push(`${msgs.length} msgs`);
    const isActive = activeChat.kind === "group" && activeChat.id === c.id;
    return `
      <button class="chat_item ${isActive ? "active" : ""}" data-kind="group" data-id="${c.id}">
        <div class="avatar av-slate">#</div>
        <div class="chat_item_body">
          <div class="chat_item_top">
            <span class="chat_item_name">${escapeHTML(c.title)}</span>
            ${msgs.length > 0 ? `<span class="count_badge">${msgs.length}</span>` : ""}
          </div>
          <div class="chat_item_sub">${escapeHTML(subParts.join(" · "))}</div>
        </div>
      </button>`;
  }).join("");

  document.querySelectorAll(".chat_item").forEach(btn => {
    btn.onclick = () => {
      activeChat = { kind: btn.dataset.kind, id: Number(btn.dataset.id) };
      renderAll();
    };
  });
}

function renderChatStage() {
  // Ensure activeChat still exists after a preset switch or migration.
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
    avatarEl.textContent = (u.first_name || "?")[0];
    titleEl.textContent = `${u.first_name} ↔ ImSub (DM)`;
    subEl.textContent = `${meta.role} · Private chat with @${state.telegram.bot_user.username}`;
    rightEl.innerHTML = "";
    ephBar.classList.add("hidden");
    senderSel.classList.add("hidden");
    inputEl.placeholder = `Message ImSub as ${u.first_name}...`;

    // Active RequestChat reply keyboard if present
    const kbs = (state.telegram.active_keyboards && state.telegram.active_keyboards[String(u.id)]) || [];
    if (kbs.length) {
      kbBar.classList.remove("hidden");
      kbBar.innerHTML = `<span class="reply_kb_label">Telegram keyboard:</span>` +
        kbs.map(rc => `<button class="btn primary" data-reqid="${rc.request_id}">${escapeHTML(rc.label)}</button>`).join("");
      kbBar.querySelectorAll("button").forEach(btn => {
        btn.onclick = () => openShareChatModal(Number(btn.dataset.reqid));
      });
    } else {
      kbBar.classList.add("hidden");
      kbBar.innerHTML = "";
    }

    actionsBar.innerHTML = `
      <button class="action_chip accent" data-dm="/start">/start</button>
      <button class="action_chip accent" data-dm="/creator">/creator</button>
      <button class="action_chip" data-dm="/info">/info</button>
      <button class="action_chip" data-dm="/reset">/reset</button>
      <span class="action_sep"></span>
      <button class="action_chip warn" id="quickSubEndBtn">Simulate Bob Sub Ended</button>
      <button class="action_chip" id="quickJumpGraceBtn">Expire Grace Now</button>
    `;
    actionsBar.querySelectorAll("[data-dm]").forEach(btn => {
      btn.onclick = async () => {
        state = await api("/api/message", { user_id: activeChat.id, chat_id: activeChat.id, text: btn.dataset.dm });
        renderAll();
      };
    });
    document.getElementById("quickSubEndBtn").onclick = simulateBobSubEnd;
    document.getElementById("quickJumpGraceBtn").onclick = jumpGraceNow;

    renderBubbles(rawMsgs, activeChat.id, activeChat.id, 0);
    return;
  }

  // Group Chat View
  const chat = groupChats().find(c => c.id === activeChat.id);
  const members = (state.telegram.members && state.telegram.members[String(chat.id)]) || [];
  const activeMembers = members.filter(m => m.status !== "left" && m.status !== "kicked");
  const memberNames = activeMembers.map(m => {
    const tag = m.tag ? ` [${m.tag}]` : "";
    return `${userName(m.user_id)}${tag}`;
  });

  avatarEl.className = "avatar lg av-slate";
  avatarEl.textContent = "#";
  titleEl.textContent = chat.title + (chat.is_forum ? " (Forum)" : "");
  subEl.textContent = `${activeMembers.length} in group: ${memberNames.join(", ")}`;
  rightEl.innerHTML = "";
  kbBar.classList.add("hidden");

  // Ephemeral viewer perspective selector
  const ephRecipients = [...new Set(rawMsgs.filter(m => m.ephemeral_user_id > 0).map(m => m.ephemeral_user_id))];
  ephBar.classList.remove("hidden");
  const filterBtns = [
    { key: "public", label: "Public (Everyone)" },
    { key: "all", label: "All Messages" },
    ...ephRecipients.map(uid => ({ key: String(uid), label: `${userName(uid)}'s view` }))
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

  ephBar.innerHTML = `
    <strong>View chat as:</strong>
    <div class="seg_group">
      ${filterBtns.map(b => `<button class="seg_btn ${groupViewFilter === b.key ? "active" : ""}" data-filter="${escapeHTML(b.key)}">${escapeHTML(b.label)}</button>`).join("")}
    </div>
    ${hiddenCount > 0 ? `<span class="hidden_note">${hiddenCount} private ephemeral ${hiddenCount === 1 ? "notice" : "notices"} hidden from this view</span>` : ""}`;
  ephBar.querySelectorAll("[data-filter]").forEach(btn => {
    btn.onclick = () => { groupViewFilter = btn.dataset.filter; renderChatStage(); };
  });

  // Group sender selector
  const prevSender = Number(senderSel.value || 100);
  senderSel.innerHTML = humanUsers().map(u => `<option value="${u.id}">As ${escapeHTML(u.first_name)}</option>`).join("");
  senderSel.value = humanUsers().some(u => u.id === prevSender) ? String(prevSender) : "100";
  senderSel.classList.remove("hidden");
  inputEl.placeholder = `Send message to ${chat.title}...`;

  actionsBar.innerHTML = `
    <button class="action_chip accent" id="grpJoinDaveBtn">+ Join as Dave (unverified)</button>
    <button class="action_chip" id="grpLinkCmdBtn">/linkgroup</button>
    <button class="action_chip" id="grpUnlinkCmdBtn">/unlinkgroup</button>
    <span class="action_sep"></span>
    <button class="action_chip warn" id="grpSubEndBtn">Simulate Bob Sub Ended</button>
    <button class="action_chip" id="grpAdvance7dBtn">Advance +7d &amp; Sweep</button>
  `;
  document.getElementById("grpJoinDaveBtn").onclick = async () => {
    state = await api("/api/group/join", { chat_id: chat.id, user_id: 400 });
    showToast("Dave joined " + chat.title + " unverified");
    renderAll();
  };
  document.getElementById("grpLinkCmdBtn").onclick = async () => {
    const sender = Number(senderSel.value || 100);
    state = await api("/api/message", { user_id: sender, chat_id: chat.id, text: "/linkgroup" });
    renderAll();
  };
  document.getElementById("grpUnlinkCmdBtn").onclick = async () => {
    const sender = Number(senderSel.value || 100);
    state = await api("/api/message", { user_id: sender, chat_id: chat.id, text: "/unlinkgroup" });
    renderAll();
  };
  document.getElementById("grpSubEndBtn").onclick = simulateBobSubEnd;
  document.getElementById("grpAdvance7dBtn").onclick = async () => {
    state = await api("/api/clock/advance", { duration: "169h", run_elapsed_jobs: true });
    showToast("Advanced +7d1h and ran elapsed policy sweeps");
    renderAll();
  };

  renderBubbles(filtered, chat.id, Number(senderSel.value || 100), hiddenCount);
}

function renderBubbles(msgs, chatID, actorID, hiddenEphemeralCount) {
  const container = document.getElementById("chatTimeline");
  if (!msgs.length) {
    if (chatID < 0 && hiddenEphemeralCount > 0) {
      container.innerHTML = `
        <div class="empty_chat">
          <strong>Zero public messages in this group</strong>
          ${hiddenEphemeralCount} private ephemeral ${hiddenEphemeralCount === 1 ? "notice was" : "notices were"} delivered only to the relevant user &amp; group admins. Use <b>View chat as</b> above to inspect them.
        </div>`;
    } else if (chatID < 0) {
      container.innerHTML = `
        <div class="empty_chat">
          <strong>No messages in this group yet</strong>
          Try clicking <b>+ Join as Dave (unverified)</b> or <b>/unlinkgroup</b> below to see how ImSub responds.
        </div>`;
    } else {
      container.innerHTML = `
        <div class="empty_chat">
          <strong>No DM messages for ${escapeHTML(userName(chatID))} yet</strong>
          Tap <b>/start</b> or <b>/creator</b> below to begin.
        </div>`;
    }
    return;
  }

  container.innerHTML = msgs.map(m => {
    const isEph = m.ephemeral_user_id > 0;
    const pills = [
      isEph ? `<span class="pill eph">Only visible to ${escapeHTML(userName(m.ephemeral_user_id))}</span>` : "",
      m.thread_id ? `<span class="pill topic">Topic #${m.thread_id}</span>` : "",
      m.edited ? `<span class="pill">edited</span>` : "",
      m.deleted ? `<span class="pill">deleted</span>` : ""
    ].filter(Boolean).join("");
    const docHTML = m.document_name ? `
      <details class="doc_box">
        <summary>📎 ${escapeHTML(m.document_name)}</summary>
        <pre>${escapeHTML(m.document_body)}</pre>
      </details>` : "";
    const btnsHTML = (m.buttons && m.buttons.length) ? `
      <div class="media_wrap"><table class="bot_buttons_table"><tbody>
        ${m.buttons.map(row => `<tr>${row.map(b => `
          <td class="bot_button_row">
            <div class="bot_button ${escapeHTML(b.style || "")} ${b.kind === "disabled" ? "disabled" : ""}">
              <a href="#" class="sim_btn" data-msg="${m.id}" data-chat="${chatID}" data-ephemeral-user="${m.ephemeral_user_id || 0}" data-kind="${escapeHTML(b.kind)}" data-target="${escapeHTML(b.target || "")}">
                <div class="bot_button_label">${b.icon_custom_emoji_id ? '<span class="bot_button_icon"></span>' : ''}${escapeHTML(b.text)}</div>
              </a>
            </div>
          </td>`).join("")}</tr>`).join("")}
      </tbody></table></div>` : "";

    return `
      <div class="bubble_row ${m.is_bot ? "is_bot" : "is_user"} ${m.deleted ? "is_deleted" : ""}">
        <div class="bubble ${isEph ? "is_ephemeral" : ""}">
          <div class="bubble_head">
            <span>${escapeHTML(m.from_name)}</span>
            ${pills}
          </div>
          <div class="bubble_text">${m.is_bot ? (m.text || "") : escapeHTML(m.text || "")}</div>
          ${docHTML}
        </div>
        ${btnsHTML}
      </div>`;
  }).join("");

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
        state = await api("/api/callback", { user_id: clicker, chat_id: cid, message_id: msgID, data: target });
        const lastAck = (state.telegram.callback_answers || []).slice(-1)[0];
        if (lastAck && lastAck.text) showToast((lastAck.show_alert ? "Alert: " : "") + lastAck.text);
        renderAll();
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
          activeChat = { kind: "dm", id: clicker };
          state = await api("/api/message", { user_id: clicker, chat_id: clicker, text: "/start " + payload });
          showToast(`Switched to ${userName(clicker)}'s DM (/start ${payload})`);
          renderAll();
          return;
        }
        if (target.startsWith("https://t.me/+sandbox_")) {
          const joiner = activeChat.kind === "dm" ? activeChat.id : Number(document.getElementById("groupSenderSelect").value || 200);
          state = await api("/api/invite", { user_id: joiner, invite_url: target });
          showToast(`${userName(joiner)} used the invite link`);
          renderAll();
          return;
        }
        window.open(target, "_blank", "noopener");
      }
    };
  });
  container.scrollTop = container.scrollHeight;
}

async function simulateBobSubEnd() {
  const resp = await api("/api/eventsub", {
    subscription_type: "channel.subscription.end",
    broadcaster_user_id: "tw_alice",
    user_id: "tw_bob",
    is_permanent: true,
    mutate_twitch_truth: true
  });
  state = resp.state;
  showToast("Simulated Bob's Twitch subscription ending (EventSub 204)");
  renderAll();
}

async function jumpGraceNow() {
  state = await api("/api/clock/jump-grace", {});
  showToast("Jumped past grace deadline and ran grace removal job");
  renderAll();
}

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
      state = resp.state;
      showToast(`EventSub HTTP ${resp.http.status}`);
      renderAll();
    };
    document.getElementById("replayEsBtn").onclick = async () => {
      const resp = await api("/api/eventsub/replay", {});
      state = resp.state;
      showToast(`Replay HTTP ${resp.http.status}`);
      renderAll();
    };
    const mutateTruth = (kind, enabled) => async () => {
      state = await api("/api/twitch/truth", {
        kind,
        broadcaster_id: document.getElementById("truthBroadcaster").value,
        user_id: document.getElementById("truthUser").value,
        enabled
      });
      showToast(`Updated Twitch truth (${kind}=${enabled})`);
      renderAll();
    };
    document.getElementById("truthSubOn").onclick = mutateTruth("sub", true);
    document.getElementById("truthSubOff").onclick = mutateTruth("sub", false);
    document.getElementById("truthBanOn").onclick = mutateTruth("ban", true);
    document.getElementById("truthBanOff").onclick = mutateTruth("ban", false);
    document.getElementById("tokExpire").onclick = async () => {
      state = await api("/api/twitch/tokens", { action: "expire", user_id: document.getElementById("truthBroadcaster").value });
      showToast("Expired creator access token");
      renderAll();
    };
    document.getElementById("tokRevoke").onclick = async () => {
      state = await api("/api/twitch/tokens", { action: "revoke", user_id: document.getElementById("truthBroadcaster").value });
      showToast("Revoked creator tokens");
      renderAll();
    };
    return;
  }

  if (devTab === "time") {
    body.innerHTML = `
      <div class="card">
        <h4>Virtual Clock</h4>
        <div class="kv_row">
          <button class="btn sm" data-adv="15m">+15m</button>
          <button class="btn sm" data-adv="1h">+1h</button>
          <button class="btn sm" data-adv="24h">+24h</button>
          <button class="btn sm" data-adv="168h">+7d</button>
          <button class="btn sm warn" id="devJumpGraceBtn">Jump Grace Due</button>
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
        state = await api("/api/clock/advance", {
          duration: btn.dataset.adv,
          run_elapsed_jobs: document.getElementById("devRunElapsedChk").checked
        });
        showToast("Advanced clock by " + btn.dataset.adv);
        renderAll();
      };
    });
    document.getElementById("devJumpGraceBtn").onclick = jumpGraceNow;
    body.querySelectorAll("[data-job]").forEach(btn => {
      btn.onclick = async () => {
        state = await api("/api/job/run", { name: btn.dataset.job });
        showToast("Ran job: " + btn.dataset.job);
        renderAll();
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
        <label class="chk" style="margin-top:6px"><input type="checkbox" id="showDeletedChk" ${showDeleted ? "checked" : ""}> Show deleted messages in chats</label>
      </div>`;

    document.getElementById("devGrpSel").onchange = e => {
      activeChat = { kind: "group", id: Number(e.target.value) };
      renderAll();
    };
    document.getElementById("applyBotRightsBtn").onclick = async () => {
      state = await api("/api/group/bot-rights", {
        chat_id: Number(document.getElementById("devGrpSel").value),
        status: "administrator",
        can_invite_users: document.getElementById("botInviteChk").checked,
        can_restrict_members: document.getElementById("botRestrictChk").checked,
        can_manage_tags: document.getElementById("botTagsChk").checked
      });
      renderAll();
    };
    document.getElementById("removeBotBtn").onclick = async () => {
      state = await api("/api/group/bot-rights", {
        chat_id: Number(document.getElementById("devGrpSel").value),
        status: botActive ? "left" : "administrator",
        can_invite_users: !botActive,
        can_restrict_members: !botActive,
        can_manage_tags: !botActive
      });
      renderAll();
    };
    document.getElementById("directJoinBtn").onclick = async () => {
      state = await api("/api/group/join", {
        chat_id: Number(document.getElementById("devGrpSel").value),
        user_id: Number(document.getElementById("directJoinSel").value)
      });
      renderAll();
    };
    body.querySelectorAll("[data-leave]").forEach(btn => {
      btn.onclick = async () => {
        state = await api("/api/group/leave", {
          chat_id: Number(document.getElementById("devGrpSel").value),
          user_id: Number(btn.dataset.leave)
        });
        renderAll();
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

function openOAuthModal(oauthState) {
  pendingOAuthState = oauthState;
  document.getElementById("oauthStateCode").textContent = oauthState;
  const sel = document.getElementById("oauthUserSelect");
  sel.innerHTML = (state.twitch.users || []).map(u => `<option value="${escapeHTML(u.id)}">${escapeHTML(u.display_name)} (${escapeHTML(u.id)})</option>`).join("");
  document.getElementById("oauthLaunchFrame").src = "/auth/start/" + encodeURIComponent(oauthState);
  document.getElementById("oauthModal").showModal();
}

function openShareChatModal(reqID) {
  pendingShareReqID = reqID;
  const sel = document.getElementById("shareChatSelect");
  sel.innerHTML = groupChats().map(c => `<option value="${c.id}">${escapeHTML(c.title)}</option>`).join("");
  document.getElementById("shareChatModal").showModal();
}

function populatePresetDropdown() {
  const sel = document.getElementById("presetSelect");
  const byID = new Map(presets.map(p => [p.id, p]));
  const used = new Set();
  const groupsHTML = SCENARIO_GROUPS.map(g => {
    const opts = g.ids.map(id => byID.get(id)).filter(Boolean).map(p => {
      used.add(p.id);
      return `<option value="${escapeHTML(p.id)}">${escapeHTML(p.title)}</option>`;
    }).join("");
    return opts ? `<optgroup label="${escapeHTML(g.label)}">${opts}</optgroup>` : "";
  }).join("");
  const extra = presets.filter(p => !used.has(p.id)).map(p => `<option value="${escapeHTML(p.id)}">${escapeHTML(p.title)}</option>`).join("");
  sel.innerHTML = groupsHTML + (extra ? `<optgroup label="Other">${extra}</optgroup>` : "");
  sel.value = state.scenario || "baseline";
}

function renderAll() {
  if (!state) return;
  renderTopbar();
  renderStoryCard();
  renderSidebarLists();
  renderChatStage();
  renderDevDrawer();
}

async function init() {
  [presets, state] = await Promise.all([api("/api/presets"), api("/api/state")]);
  populatePresetDropdown();
  focusScenarioDefault(state.scenario || "baseline");

  document.getElementById("presetSelect").onchange = async e => {
    await loadPreset(e.target.value);
    showToast("Loaded: " + (presets.find(p => p.id === e.target.value)?.title || e.target.value));
  };
  document.getElementById("resetScenarioBtn").onclick = async () => {
    const id = state.scenario || "baseline";
    await loadPreset(id);
    showToast("Scenario reset");
  };
  document.getElementById("devToggleBtn").onclick = () => { devOpen = !devOpen; renderTopbar(); renderDevDrawer(); };
  document.getElementById("devCloseBtn").onclick = () => { devOpen = false; renderTopbar(); };
  document.getElementById("devTabs").querySelectorAll("button").forEach(btn => {
    btn.onclick = () => { devTab = btn.dataset.tab; renderDevDrawer(); };
  });

  document.getElementById("chatComposer").onsubmit = async ev => {
    ev.preventDefault();
    const input = document.getElementById("chatInput");
    const text = input.value.trim();
    if (!text) return;
    input.value = "";
    if (activeChat.kind === "dm") {
      state = await api("/api/message", { user_id: activeChat.id, chat_id: activeChat.id, text });
    } else {
      const sender = Number(document.getElementById("groupSenderSelect").value || 100);
      state = await api("/api/message", { user_id: sender, chat_id: activeChat.id, text });
    }
    renderAll();
  };

  document.getElementById("oauthApproveBtn").onclick = async () => {
    const scopes = Array.from(document.querySelectorAll("#oauthForm input[type=checkbox]:checked")).map(i => i.value);
    const resp = await api("/api/oauth", {
      state: pendingOAuthState,
      twitch_user_id: document.getElementById("oauthUserSelect").value,
      scopes,
      deny: false
    });
    document.getElementById("oauthModal").close();
    state = resp.state;
    showToast("Twitch account connected");
    renderAll();
  };
  document.getElementById("oauthDenyBtn").onclick = async () => {
    const resp = await api("/api/oauth", { state: pendingOAuthState, deny: true });
    document.getElementById("oauthModal").close();
    state = resp.state;
    showToast("Twitch OAuth denied");
    renderAll();
  };
  document.getElementById("shareConfirmBtn").onclick = async () => {
    const sharer = activeChat.kind === "dm" ? activeChat.id : 100;
    state = await api("/api/group/share", {
      user_id: sharer,
      request_id: pendingShareReqID,
      shared_chat_id: Number(document.getElementById("shareChatSelect").value),
      grant_manage_tags: document.getElementById("shareGrantTagsChk").checked
    });
    document.getElementById("shareChatModal").close();
    renderAll();
  };

  renderAll();
  const es = new EventSource("/api/events");
  es.onmessage = async () => {
    state = await api("/api/state");
    renderAll();
  };
}

init().catch(err => showToast("Init failed: " + err.message, true));
