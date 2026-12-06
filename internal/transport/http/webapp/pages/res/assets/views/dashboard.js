import { api, ApiError } from "../api.js";
import { showApiError } from "../errors.js";
import { hapticNotify, hapticSelection } from "../haptics.js";
import { confirm } from "./confirm-dialog.js";

export const GRACE_OPTIONS = [
  ["off", "Off"],
  ["24h", "24 hours"],
  ["48h", "48 hours"],
  ["72h", "72 hours"],
];

function openExternalLink(url) {
  const tg = window.Telegram && window.Telegram.WebApp;
  if (tg && typeof tg.openLink === "function") {
    tg.openLink(url);
  } else {
    window.open(url, "_blank", "noopener,noreferrer");
  }
}

export async function renderDashboard(app, isCurrent = () => true) {
  app.innerHTML = `<div class="loading" role="status">Loading…</div>`;
  try {
    const status = await api.status();
    if (!isCurrent()) return;
    renderLoaded(app, status, isCurrent);
  } catch (err) {
    if (!isCurrent()) return;
    renderError(app, err, isCurrent);
  }
}

function renderError(app, err, isCurrent) {
  if (err instanceof ApiError && err.code === "not_registered") {
    app.innerHTML = `
      <div class="empty">
        <p>No creator account linked yet.</p>
        <p>Open the bot chat and send <code>/creator</code> to get started.</p>
      </div>`;
    return;
  }
  if (err instanceof ApiError && err.code === "invalid_init_data") {
    app.innerHTML = `
      <div class="error">
        <p>Your session expired. Close and reopen this from Telegram.</p>
      </div>`;
    return;
  }
  app.innerHTML = `
    <div class="error">
      <p>Couldn't load your settings.</p>
      <button class="retry" type="button">Retry</button>
    </div>`;
  app.querySelector(".retry").addEventListener("click", () => renderDashboard(app, isCurrent));
}

function renderLoaded(app, status, isCurrent) {
  const c = status.creator;
  const groups = status.groups || [];
  const hasGroups = groups.length > 0;
  const reconnectNeeded = c.auth_status !== "healthy";

  const el = document.createElement("div");
  el.innerHTML = `
    <h1>Creator Settings</h1>

    ${status.is_degraded ? `<div class="banner">Some live Twitch status details are temporarily unavailable. Settings below still work.</div>` : ""}

    <div class="card">
      <div class="row">
        <span class="label">Twitch</span>
        <span class="value">${escapeHTML(c.twitch_display_name || c.twitch_login)}</span>
      </div>
      <div class="row">
        <span class="label">Status</span>
        <span class="value">${reconnectNeeded ? "⚠️ Needs reconnect" : "✅ Healthy"}</span>
      </div>
      <div class="row">
        <span class="label">Subscribers</span>
        <span class="value">${status.subscriber_count ?? "—"}</span>
      </div>
    </div>

    ${reconnectNeeded ? `<button class="btn primary" type="button" data-action="reconnect">Reconnect Twitch</button>` : ""}

    <h2>Groups</h2>
    <div class="card" id="groups-list">
      ${groups
        .map(
          (g) => `
        <div class="list-item" data-chat-id="${g.chat_id}">
          <span>${escapeHTML(g.group_name || String(g.chat_id))}</span>
          <span class="chevron">›</span>
        </div>`
        )
        .join("") || `<p class="empty">No groups linked yet. Use /creator in the bot chat to link a group.</p>`}
    </div>

    ${hasGroups ? `
    <h2>Subscription-end grace period</h2>
    <div class="card">
      ${GRACE_OPTIONS.map(
        ([val, label]) =>
          `<button class="btn${c.subscription_end_grace === val ? " active" : ""}" type="button" data-grace="${val}">${label}</button>`
      ).join("")}
    </div>

    <h2>Blocklist sync</h2>
    <div class="card">
      <div class="toggle-row">
        <span>Sync Twitch bans to groups</span>
        <button class="btn${c.blocklist_sync_enabled ? " active" : ""}" type="button" data-blocklist="${!c.blocklist_sync_enabled}">
          ${c.blocklist_sync_enabled ? "On" : "Off"}
        </button>
      </div>
    </div>
    ` : ""}
  `;
  app.innerHTML = "";
  app.appendChild(el);

  const setBusy = (busy) => {
    el.querySelectorAll("button").forEach((b) => {
      b.disabled = busy;
    });
  };

  async function startReconnect() {
    setBusy(true);
    try {
      const { oauth_url } = await api.oauthStart();
      openExternalLink(oauth_url);
    } catch (err) {
      hapticNotify("error");
      showApiError(err, "Couldn't start Twitch reconnect.");
    } finally {
      if (isCurrent()) setBusy(false);
    }
  }

  const reconnectBtn = el.querySelector('[data-action="reconnect"]');
  if (reconnectBtn) {
    reconnectBtn.addEventListener("click", startReconnect);
  }

  el.querySelectorAll("[data-chat-id]").forEach((item) => {
    item.addEventListener("click", () => {
      hapticSelection();
      window.location.hash = `#/groups/${item.dataset.chatId}`;
    });
  });

  el.querySelectorAll("[data-grace]").forEach((btn) => {
    btn.addEventListener("click", async () => {
      setBusy(true);
      try {
        await api.updateGrace(btn.dataset.grace);
        hapticSelection();
        renderDashboard(app, isCurrent);
      } catch (err) {
        hapticNotify("error");
        showApiError(err, "Couldn't update grace period.");
        if (isCurrent()) renderDashboard(app, isCurrent);
      }
    });
  });

  const blocklistBtn = el.querySelector("[data-blocklist]");
  if (blocklistBtn) {
    blocklistBtn.addEventListener("click", async () => {
      setBusy(true);
      try {
        await api.updateBlocklist(blocklistBtn.dataset.blocklist === "true");
        hapticNotify("success");
        renderDashboard(app, isCurrent);
      } catch (err) {
        hapticNotify("error");
        if (err instanceof ApiError && err.code === "missing_scopes") {
          const wantReconnect = await confirm(
            "Blocklist sync needs extra Twitch permissions. Reconnect Twitch now?"
          );
          if (wantReconnect) {
            await startReconnect();
            return;
          }
        } else {
          showApiError(err, "Couldn't update blocklist sync.");
        }
        if (isCurrent()) renderDashboard(app, isCurrent);
      }
    });
  }
}

export function escapeHTML(s) {
  return String(s ?? "")
    .replaceAll("&", "&amp;")
    .replaceAll("<", "&lt;")
    .replaceAll(">", "&gt;")
    .replaceAll('"', "&quot;")
    .replaceAll("'", "&#39;");
}
