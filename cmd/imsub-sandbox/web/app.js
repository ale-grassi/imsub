let state = null;
let presets = [];
let selectedUserID = 100;
let selectedGroupID = -1001;
let inspectorTab = "twitch";
let pendingOAuthState = "";
let pendingShareReqID = 0;

function showToast(msg, isErr) {
  const el = document.getElementById("toastBar");
  el.textContent = msg;
  el.classList.toggle("error", !!isErr);
  el.classList.remove("hidden");
  clearTimeout(window.__toastTimer);
  window.__toastTimer = setTimeout(() => el.classList.add("hidden"), 4500);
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

function renderTopbar() {
  document.getElementById("scenarioBadge").textContent = state.scenario || "custom";
  document.getElementById("clockDisplay").textContent = new Date(state.now).toISOString().replace("T", " ").replace(".000Z", " UTC");

  const snapSel = document.getElementById("snapSelect");
  const prevSnap = snapSel.value;
  snapSel.innerHTML = (state.snapshots || []).map(n => `<option value="${escapeHTML(n)}">${escapeHTML(n)}</option>`).join("") || `<option value="">(no snapshots)</option>`;
  if (prevSnap && (state.snapshots || []).includes(prevSnap)) snapSel.value = prevSnap;
}

function renderPeople() {
  const users = humanUsers();
  if (!users.find(u => u.id === selectedUserID) && users.length) selectedUserID = users[0].id;

  const tabs = document.getElementById("peopleTabs");
  tabs.innerHTML = users.map(u => `
    <button class="tab ${u.id === selectedUserID ? "active" : ""}" data-uid="${u.id}">
      ${escapeHTML(u.first_name)} (${u.id})
    </button>`).join("");
  tabs.querySelectorAll("button").forEach(btn => {
    btn.onclick = () => { selectedUserID = Number(btn.dataset.uid); renderAll(); };
  });

  const msgs = (state.telegram.messages && state.telegram.messages[String(selectedUserID)]) || [];
  renderTimeline(document.getElementById("dmTimeline"), msgs, selectedUserID, selectedUserID);

  const kbBar = document.getElementById("replyKeyboardBar");
  const kbs = (state.telegram.active_keyboards && state.telegram.active_keyboards[String(selectedUserID)]) || [];
  if (kbs.length) {
    kbBar.classList.remove("hidden");
    kbBar.innerHTML = kbs.map(rc => `<button class="btn primary" data-reqid="${rc.request_id}">${escapeHTML(rc.label)}</button>`).join("");
    kbBar.querySelectorAll("button").forEach(btn => {
      btn.onclick = () => openShareChatModal(Number(btn.dataset.reqid));
    });
  } else {
    kbBar.classList.add("hidden");
    kbBar.innerHTML = "";
  }
}

function renderGroups() {
  const chats = groupChats();
  if (!chats.find(c => c.id === selectedGroupID) && chats.length) selectedGroupID = chats[0].id;

  const tabs = document.getElementById("groupTabs");
  tabs.innerHTML = chats.map(c => `
    <button class="tab ${c.id === selectedGroupID ? "active" : ""}" data-cid="${c.id}">
      ${escapeHTML(c.title)}${c.is_forum ? " (Forum)" : ""}
    </button>`).join("");
  tabs.querySelectorAll("button").forEach(btn => {
    btn.onclick = () => { selectedGroupID = Number(btn.dataset.cid); renderAll(); };
  });

  const members = (state.telegram.members && state.telegram.members[String(selectedGroupID)]) || [];
  const botID = state.telegram.bot_user.id;
  const botMem = members.find(m => m.user_id === botID) || { status: "left" };
  const botActive = botMem.status === "administrator" || botMem.status === "creator";

  const ctrl = document.getElementById("groupControls");
  ctrl.innerHTML = `
    <div class="kv_row">
      <strong>Bot rights (${escapeHTML(botMem.status)})</strong>
      <div>
        <label class="chk"><input type="checkbox" id="botInviteChk" ${botMem.can_invite_users ? "checked" : ""}> invite</label>
        <label class="chk"><input type="checkbox" id="botRestrictChk" ${botMem.can_restrict_members ? "checked" : ""}> restrict</label>
        <label class="chk"><input type="checkbox" id="botTagsChk" ${botMem.can_manage_tags ? "checked" : ""}> tags</label>
        <button class="btn sm" id="applyBotRightsBtn">Apply</button>
        <button class="btn sm danger" id="removeBotBtn">${botActive ? "Remove Bot" : "Add Bot"}</button>
      </div>
    </div>`;
  document.getElementById("applyBotRightsBtn").onclick = async () => {
    state = await api("/api/group/bot-rights", {
      chat_id: selectedGroupID,
      status: "administrator",
      can_invite_users: document.getElementById("botInviteChk").checked,
      can_restrict_members: document.getElementById("botRestrictChk").checked,
      can_manage_tags: document.getElementById("botTagsChk").checked
    });
    renderAll();
  };
  document.getElementById("removeBotBtn").onclick = async () => {
    state = await api("/api/group/bot-rights", {
      chat_id: selectedGroupID,
      status: botActive ? "left" : "administrator",
      can_invite_users: !botActive,
      can_restrict_members: !botActive,
      can_manage_tags: !botActive
    });
    renderAll();
  };

  const userMap = new Map((state.telegram.users || []).map(u => [u.id, u]));
  const roster = document.getElementById("groupRoster");
  const activeMembers = members.filter(m => m.status !== "left" && m.status !== "kicked");
  const joinOptions = humanUsers().map(u => `<option value="${u.id}">${escapeHTML(u.first_name)} (${u.id})</option>`).join("");
  roster.innerHTML = `
    <div class="kv_row">
      <strong>Members (${activeMembers.length})</strong>
      <div>
        <select id="directJoinSel">${joinOptions}</select>
        <button class="btn sm" id="directJoinBtn">Direct Join</button>
      </div>
    </div>
    ${members.map(m => {
      const u = userMap.get(m.user_id) || { first_name: "User " + m.user_id };
      const leaveBtn = (m.status !== "left" && m.status !== "kicked" && !u.is_bot)
        ? `<button class="btn sm" data-leave="${m.user_id}">Leave</button>` : "";
      const tag = m.tag ? `<span class="tag_pill">${escapeHTML(m.tag)}</span>` : "";
      return `<div class="roster_row">
        <span>${escapeHTML(u.first_name)} (${m.user_id}) <span class="status_pill">${escapeHTML(m.status)}</span> ${tag}</span>
        <span>${leaveBtn}</span>
      </div>`;
    }).join("")}`;
  document.getElementById("directJoinBtn").onclick = async () => {
    state = await api("/api/group/join", { chat_id: selectedGroupID, user_id: Number(document.getElementById("directJoinSel").value) });
    renderAll();
  };
  roster.querySelectorAll("[data-leave]").forEach(btn => {
    btn.onclick = async () => {
      state = await api("/api/group/leave", { chat_id: selectedGroupID, user_id: Number(btn.dataset.leave) });
      renderAll();
    };
  });

  const senderSel = document.getElementById("groupSenderSelect");
  const prevSender = senderSel.value;
  senderSel.innerHTML = joinOptions;
  if (prevSender) senderSel.value = prevSender;

  const msgs = (state.telegram.messages && state.telegram.messages[String(selectedGroupID)]) || [];
  renderTimeline(document.getElementById("groupTimeline"), msgs, selectedGroupID, Number(senderSel.value || selectedUserID));
}

function renderTimeline(container, msgs, chatID, actorID) {
  if (!msgs.length) {
    container.innerHTML = `<p class="muted">No messages yet.</p>`;
    return;
  }
  container.innerHTML = msgs.map(m => {
    const initials = (m.from_name || "?").slice(0, 1).toUpperCase();
    const badges = [
      m.edited ? `<span class="msg_meta">edited</span>` : "",
      m.deleted ? `<span class="msg_meta">deleted</span>` : "",
      m.thread_id ? `<span class="msg_meta">topic #${m.thread_id}</span>` : "",
      m.ephemeral_user_id ? `<span class="ephemeral_badge">ephemeral &rarr; ${m.ephemeral_user_id}</span>` : ""
    ].join("");
    const docHTML = m.document_name ? `
      <details class="doc_box">
        <summary>Document: ${escapeHTML(m.document_name)}</summary>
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
      <div class="msg_wrap ${m.deleted ? "deleted" : ""}">
        <div class="message default clearfix ${m.is_bot ? "" : "user_bubble"}">
          <div class="pull_left userpic_wrap">
            <div class="userpic userpic4" style="width:36px;height:36px">
              <div class="initials" style="line-height:36px">${escapeHTML(initials)}</div>
            </div>
          </div>
          <div class="body" style="margin-left:48px">
            <div class="from_name">${escapeHTML(m.from_name)} <span class="msg_meta">#${m.id}</span>${badges}</div>
            <div class="text">${m.is_bot ? (m.text || "") : escapeHTML(m.text || "")}</div>
            ${docHTML}
            ${btnsHTML}
          </div>
        </div>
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
        showToast("Copied: " + target);
        return;
      }
      if (kind === "callback") {
        const clicker = cid < 0 ? Number(document.getElementById("groupSenderSelect").value || 100) : actorID;
        state = await api("/api/callback", { user_id: clicker, chat_id: cid, message_id: msgID, data: target });
        const lastAck = (state.telegram.callback_answers || []).slice(-1)[0];
        if (lastAck && lastAck.text) showToast((lastAck.show_alert ? "ALERT: " : "") + lastAck.text);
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
            : (cid < 0 ? Number(document.getElementById("groupSenderSelect").value || selectedUserID) : selectedUserID);
          selectedUserID = clicker;
          state = await api("/api/message", { user_id: clicker, chat_id: clicker, text: "/start " + payload });
          showToast(`Opened /start ${payload} in DM for user ${clicker}`);
          renderAll();
          return;
        }
        if (target.startsWith("https://t.me/+sandbox_")) {
          state = await api("/api/invite", { user_id: selectedUserID, invite_url: target });
          showToast("Opened invite link as user " + selectedUserID);
          renderAll();
          return;
        }
        window.open(target, "_blank", "noopener");
      }
    };
  });
  container.scrollTop = container.scrollHeight;
}

function renderInspector() {
  const body = document.getElementById("inspectorBody");
  if (inspectorTab === "twitch") {
    const twUsers = state.twitch.users || [];
    const userOpts = twUsers.map(u => `<option value="${escapeHTML(u.id)}">${escapeHTML(u.display_name)} (${escapeHTML(u.id)})</option>`).join("");
    const subs = state.twitch.subscribers || {};
    const bans = state.twitch.bans || {};
    body.innerHTML = `
      <div class="card">
        <h4>Send Signed EventSub Webhook</h4>
        <div class="kv_row">
          <select id="esType">
            <option value="channel.subscribe">channel.subscribe</option>
            <option value="channel.subscription.end">channel.subscription.end</option>
            <option value="channel.ban">channel.ban (permanent)</option>
            <option value="channel.ban.timeout">channel.ban (timeout - ignored)</option>
            <option value="channel.unban">channel.unban</option>
            <option value="user.authorization.revoke">user.authorization.revoke</option>
          </select>
        </div>
        <div class="kv_row">
          <label>Broadcaster <select id="esBroadcaster">${userOpts}</select></label>
          <label>User <select id="esUser">${userOpts}</select></label>
        </div>
        <div class="kv_row">
          <label class="chk"><input type="checkbox" id="esMutateTruth" checked> Also update Twitch truth</label>
          <div>
            <button class="btn primary sm" id="sendEsBtn">Send Webhook</button>
            <button class="btn sm" id="replayEsBtn" ${state.has_last_event ? "" : "disabled"}>Replay Last</button>
          </div>
        </div>
      </div>
      <div class="card">
        <h4>Silent Twitch Truth (Reproduce Missed Webhooks)</h4>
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
            <button class="btn sm" id="tokExpire">Expire Token</button>
            <button class="btn sm danger" id="tokRevoke">Revoke Token</button>
          </div>
        </div>
        <div class="mono" style="margin-top:6px">
          <div><strong>Subscribers:</strong> ${escapeHTML(JSON.stringify(subs))}</div>
          <div><strong>Bans:</strong> ${escapeHTML(JSON.stringify(bans))}</div>
        </div>
      </div>
      <div class="card">
        <h4>Active EventSub Subscriptions (${(state.twitch.eventsubs || []).length})</h4>
        <div class="mono">${(state.twitch.eventsubs || []).map(s => `<div>${escapeHTML(s.id)}: ${escapeHTML(s.Type || s.type)} (broadcaster=${escapeHTML(s.BroadcasterID || s.broadcaster_id || "app")})</div>`).join("") || "none"}</div>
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
      showToast(`EventSub HTTP ${resp.http.status}: ${resp.http.body || "ok"}`);
      renderAll();
    };
    document.getElementById("replayEsBtn").onclick = async () => {
      const resp = await api("/api/eventsub/replay", {});
      state = resp.state;
      showToast(`Replay HTTP ${resp.http.status}: ${resp.http.body || "ok"}`);
      renderAll();
    };
    const mutateTruth = (kind, enabled) => async () => {
      state = await api("/api/twitch/truth", {
        kind,
        broadcaster_id: document.getElementById("truthBroadcaster").value,
        user_id: document.getElementById("truthUser").value,
        enabled
      });
      showToast(`Twitch truth updated silently (${kind}=${enabled})`);
      renderAll();
    };
    document.getElementById("truthSubOn").onclick = mutateTruth("sub", true);
    document.getElementById("truthSubOff").onclick = mutateTruth("sub", false);
    document.getElementById("truthBanOn").onclick = mutateTruth("ban", true);
    document.getElementById("truthBanOff").onclick = mutateTruth("ban", false);
    document.getElementById("tokExpire").onclick = async () => {
      state = await api("/api/twitch/tokens", { action: "expire", user_id: document.getElementById("truthBroadcaster").value });
      showToast("Expired creator access tokens");
      renderAll();
    };
    document.getElementById("tokRevoke").onclick = async () => {
      state = await api("/api/twitch/tokens", { action: "revoke", user_id: document.getElementById("truthBroadcaster").value });
      showToast("Revoked creator tokens (refresh will 401)");
      renderAll();
    };
    return;
  }

  if (inspectorTab === "jobs") {
    body.innerHTML = `<div class="card"><h4>Background Jobs (Run On Demand)</h4>
      ${(state.jobs || []).map(j => `
        <div class="kv_row">
          <span class="mono">${escapeHTML(j.Name)} <span class="muted">(${Math.round(j.Interval / 1e9)}s)</span></span>
          <button class="btn sm" data-job="${escapeHTML(j.Name)}">Run Now</button>
        </div>`).join("")}
    </div>`;
    body.querySelectorAll("[data-job]").forEach(btn => {
      btn.onclick = async () => {
        state = await api("/api/job/run", { name: btn.dataset.job });
        showToast("Ran job: " + btn.dataset.job);
        renderAll();
      };
    });
    return;
  }

  if (inspectorTab === "redis") {
    const groups = {};
    for (const k of state.redis_keys || []) {
      (groups[k.group] ||= []).push(k);
    }
    body.innerHTML = Object.entries(groups).map(([grp, list]) => `
      <div class="card">
        <h4>${escapeHTML(grp)} (${list.length})</h4>
        ${list.map(k => `
          <div class="mono" style="margin-bottom:5px">
            <strong>${escapeHTML(k.key)}</strong> <span class="status_pill">${escapeHTML(k.type)}</span>
            ${k.ttl_seconds >= 0 ? `<span class="status_pill">ttl ${k.ttl_seconds}s</span>` : ""}
            <div class="muted">${escapeHTML(k.value)}</div>
          </div>`).join("")}
      </div>`).join("") || `<p class="muted">Redis empty.</p>`;
    return;
  }

  const calls = (state.telegram.api_calls || []).slice().reverse().slice(0, 60);
  const evts = (state.events || []).slice().reverse().slice(0, 40);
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
      <div class="mono">${evts.map(e => `
        <div>#${e.seq} <strong>${escapeHTML(e.name)}</strong> ${escapeHTML(e.outcome || "")} ${escapeHTML(JSON.stringify(e.fields || {}))}</div>`).join("") || "none"}</div>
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
  sel.innerHTML = groupChats().map(c => `<option value="${c.id}">${escapeHTML(c.title)} (${c.id})</option>`).join("");
  document.getElementById("shareChatModal").showModal();
}

function renderAll() {
  if (!state) return;
  renderTopbar();
  renderPeople();
  renderGroups();
  renderInspector();
}

async function init() {
  [presets, state] = await Promise.all([api("/api/presets"), api("/api/state")]);
  const sel = document.getElementById("presetSelect");
  sel.innerHTML = presets.map(p => `<option value="${escapeHTML(p.id)}">${escapeHTML(p.id)} — ${escapeHTML(p.title)}</option>`).join("");
  sel.value = state.scenario || "baseline";

  document.getElementById("loadPresetBtn").onclick = async () => {
    state = await api("/api/preset", { id: sel.value });
    showToast("Loaded preset: " + sel.value);
    renderAll();
  };
  document.querySelectorAll("[data-advance]").forEach(btn => {
    btn.onclick = async () => {
      state = await api("/api/clock/advance", {
        duration: btn.dataset.advance,
        run_elapsed_jobs: document.getElementById("runElapsedChk").checked
      });
      showToast("Advanced clock by " + btn.dataset.advance);
      renderAll();
    };
  });
  document.getElementById("jumpGraceBtn").onclick = async () => {
    state = await api("/api/clock/jump-grace", {});
    showToast("Jumped past next grace deadline and ran grace job");
    renderAll();
  };
  document.getElementById("saveSnapBtn").onclick = async () => {
    state = await api("/api/snapshot/save", { name: document.getElementById("snapNameInput").value });
    document.getElementById("snapNameInput").value = "";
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
  document.querySelectorAll("[data-dm-cmd]").forEach(btn => {
    btn.onclick = async () => {
      state = await api("/api/message", { user_id: selectedUserID, chat_id: selectedUserID, text: btn.dataset.dmCmd });
      renderAll();
    };
  });
  document.getElementById("dmComposer").onsubmit = async ev => {
    ev.preventDefault();
    const input = document.getElementById("dmInput");
    const text = input.value.trim();
    if (!text) return;
    input.value = "";
    state = await api("/api/message", { user_id: selectedUserID, chat_id: selectedUserID, text });
    renderAll();
  };
  document.getElementById("groupComposer").onsubmit = async ev => {
    ev.preventDefault();
    const input = document.getElementById("groupInput");
    const text = input.value.trim();
    if (!text) return;
    input.value = "";
    const sender = Number(document.getElementById("groupSenderSelect").value);
    const threadID = Number(document.getElementById("groupThreadInput").value || 0);
    state = await api("/api/message", { user_id: sender, chat_id: selectedGroupID, thread_id: threadID, text });
    renderAll();
  };
  document.getElementById("inspectorTabs").querySelectorAll("button").forEach(btn => {
    btn.onclick = () => {
      inspectorTab = btn.dataset.tab;
      document.getElementById("inspectorTabs").querySelectorAll("button").forEach(b => b.classList.toggle("active", b === btn));
      renderInspector();
    };
  });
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
    showToast("OAuth callback HTTP " + resp.http.status);
    renderAll();
  };
  document.getElementById("oauthDenyBtn").onclick = async () => {
    const resp = await api("/api/oauth", { state: pendingOAuthState, deny: true });
    document.getElementById("oauthModal").close();
    state = resp.state;
    showToast("OAuth denied (HTTP " + resp.http.status + ")");
    renderAll();
  };
  document.getElementById("shareConfirmBtn").onclick = async () => {
    state = await api("/api/group/share", {
      user_id: selectedUserID,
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
