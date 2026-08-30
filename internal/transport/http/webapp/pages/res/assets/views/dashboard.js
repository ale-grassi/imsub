import { api, ApiError } from "../api.js";

export const GRACE_OPTIONS = [
  ["off", "Off"],
  ["24h", "24 hours"],
  ["48h", "48 hours"],
  ["72h", "72 hours"],
];

export async function renderDashboard(app) {
  app.innerHTML = `<div class="loading" role="status">Loading…</div>`;
  try {
    const status = await api.status();
    renderLoaded(app, status);
  } catch (err) {
    renderError(app, err);
  }
}

function renderError(app, err) {
  if (err instanceof ApiError && err.code === "not_registered") {
    app.innerHTML = `
      <div class="empty">
        <p>No creator account linked yet.</p>
        <p>Open the bot chat and send <code>/creator</code> to get started.</p>
      </div>`;
    return;
  }
  app.innerHTML = `
    <div class="error">
      <p>Couldn't load your settings.</p>
      <button class="retry" type="button">Retry</button>
    </div>`;
  app.querySelector(".retry").addEventListener("click", () => renderDashboard(app));
}

function renderLoaded(app, status) {
  const c = status.creator;
  const reconnectNeeded = c.auth_status !== "healthy";

  const el = document.createElement("div");
  el.innerHTML = `
    <h1>Creator Settings</h1>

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

    ${reconnectNeeded ? `<button class="btn primary" data-action="reconnect">Reconnect Twitch</button>` : ""}

    <h2>Groups</h2>
    <div class="card" id="groups-list">
      ${(status.groups || [])
        .map(
          (g) => `
        <div class="list-item" data-chat-id="${g.chat_id}">
          <span>${escapeHTML(g.group_name || String(g.chat_id))}</span>
          <span class="chevron">›</span>
        </div>`
        )
        .join("") || `<p class="empty">No groups linked yet.</p>`}
    </div>

    <h2>Subscription-end grace period</h2>
    <div class="card">
      ${GRACE_OPTIONS.map(
        ([val, label]) =>
          `<button class="btn${c.subscription_end_grace === val ? " active" : ""}" data-grace="${val}">${label}</button>`
      ).join("")}
    </div>

    <h2>Blocklist sync</h2>
    <div class="card">
      <div class="toggle-row">
        <span>Sync Twitch bans to groups</span>
        <button class="btn${c.blocklist_sync_enabled ? " active" : ""}" data-blocklist="${!c.blocklist_sync_enabled}">
          ${c.blocklist_sync_enabled ? "On" : "Off"}
        </button>
      </div>
    </div>
  `;
  app.innerHTML = "";
  app.appendChild(el);

  const reconnectBtn = el.querySelector('[data-action="reconnect"]');
  if (reconnectBtn) {
    reconnectBtn.addEventListener("click", async () => {
      try {
        const { oauth_url } = await api.oauthStart();
        const tg = window.Telegram && window.Telegram.WebApp;
        if (tg && typeof tg.openLink === "function") {
          tg.openLink(oauth_url);
        } else {
          window.open(oauth_url, "_blank");
        }
      } catch {
        renderDashboard(app);
      }
    });
  }

  el.querySelectorAll("[data-chat-id]").forEach((item) => {
    item.addEventListener("click", () => {
      window.location.hash = `#/groups/${item.dataset.chatId}`;
    });
  });

  el.querySelectorAll("[data-grace]").forEach((btn) => {
    btn.addEventListener("click", async () => {
      try {
        await api.updateGrace(btn.dataset.grace);
        renderDashboard(app);
      } catch {
        renderDashboard(app);
      }
    });
  });

  const blocklistBtn = el.querySelector("[data-blocklist]");
  if (blocklistBtn) {
    blocklistBtn.addEventListener("click", async () => {
      try {
        await api.updateBlocklist(blocklistBtn.dataset.blocklist === "true");
        renderDashboard(app);
      } catch (err) {
        if (err instanceof ApiError && err.code === "missing_scopes") {
          alert("Reconnect Twitch to grant the scopes needed for blocklist sync.");
        }
        renderDashboard(app);
      }
    });
  }
}

export function escapeHTML(s) {
  const div = document.createElement("div");
  div.textContent = String(s ?? "");
  return div.innerHTML;
}
