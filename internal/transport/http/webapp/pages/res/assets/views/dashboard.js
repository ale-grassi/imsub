import { api, ApiError, getCachedStatus, patchCachedStatus } from "../api.js";
import { showApiError } from "../errors.js";
import { hapticNotify, hapticSelection } from "../haptics.js";
import { formatRelativeTime, initLanguage, t } from "../i18n.js";
import { showToast } from "../toast.js";
import { confirm } from "./confirm-dialog.js";

export const GRACE_KEYS = [
  ["off", "grace_off"],
  ["24h", "grace_24h"],
  ["48h", "grace_48h"],
  ["72h", "grace_72h"],
];

export function graceLabel(value) {
  const found = GRACE_KEYS.find(([val]) => val === value);
  return t(found ? found[1] : GRACE_KEYS[0][1]);
}

function policyPill(policy) {
  switch (policy) {
    case "kick":
      return { label: t("pill_kick"), tone: "danger" };
    case "grace_7d":
      return { label: t("pill_grace_7d"), tone: "warn" };
    default:
      return { label: t("pill_observe"), tone: "neutral" };
  }
}

function groupMembersMeta(g) {
  if (typeof g.tracked_count !== "number") return "";
  if (typeof g.untracked_count === "number" && g.untracked_count > 0) {
    return t("members_meta", { tracked: g.tracked_count, untracked: g.untracked_count });
  }
  return t("members_tracked_only", { tracked: g.tracked_count });
}

function openExternalLink(url) {
  const tg = window.Telegram && window.Telegram.WebApp;
  if (tg && typeof tg.openLink === "function") {
    tg.openLink(url);
  } else {
    window.open(url, "_blank", "noopener,noreferrer");
  }
}

export function renderSkeleton(app) {
  app.innerHTML = `
    <div class="skeleton-wrap" role="status" aria-label="${escapeHTML(t("loading"))}">
      <div class="skeleton skeleton-title"></div>
      <div class="skeleton skeleton-card"></div>
      <div class="skeleton skeleton-card"></div>
    </div>`;
}

export async function renderDashboard(app, isCurrent = () => true, { force = false } = {}) {
  const cached = !force ? getCachedStatus() : null;
  if (cached) {
    initLanguage(cached.language);
    renderLoaded(app, cached, isCurrent);
    return;
  }
  renderSkeleton(app);
  try {
    const status = await api.status({ force });
    if (!isCurrent()) return;
    initLanguage(status.language);
    renderLoaded(app, status, isCurrent);
  } catch (err) {
    if (!isCurrent()) return;
    renderError(app, err, isCurrent);
  }
}

function renderError(app, err, isCurrent) {
  if (err instanceof ApiError && err.code === "not_registered") {
    app.innerHTML = `
      <div class="empty-state">
        <p class="empty-title">${escapeHTML(t("not_registered_title"))}</p>
        <p class="empty-body">${escapeHTML(t("not_registered_body"))}</p>
      </div>`;
    return;
  }
  if (err instanceof ApiError && err.code === "invalid_init_data") {
    app.innerHTML = `
      <div class="empty-state error-state">
        <p class="empty-title">${escapeHTML(t("session_expired"))}</p>
      </div>`;
    return;
  }
  app.innerHTML = `
    <div class="empty-state error-state">
      <p class="empty-title">${escapeHTML(t("load_settings_failed"))}</p>
      <button class="btn primary retry" type="button">${escapeHTML(t("retry"))}</button>
    </div>`;
  app.querySelector(".retry").addEventListener("click", () =>
    renderDashboard(app, isCurrent, { force: true })
  );
}

function renderLoaded(app, status, isCurrent) {
  const scrollY = window.scrollY;
  const c = status.creator;
  const groups = status.groups || [];
  const hasGroups = groups.length > 0;
  const reconnectNeeded = c.auth_status !== "healthy";
  const lastSyncRel = formatRelativeTime(status.last_sync_at);

  const el = document.createElement("div");
  el.className = "page";
  el.innerHTML = `
    <header class="page-header">
      <h1>${escapeHTML(t("page_title"))}</h1>
    </header>

    ${status.is_degraded ? `<div class="banner">${escapeHTML(t("degraded_banner"))}</div>` : ""}

    <h2 class="section-title">${escapeHTML(t("section_account"))}</h2>
    <div class="card">
      <div class="row">
        <span class="label">${escapeHTML(t("label_twitch"))}</span>
        <span class="value">${escapeHTML(c.twitch_display_name || c.twitch_login)}</span>
      </div>
      <div class="row">
        <span class="label">${escapeHTML(t("label_status"))}</span>
        <span class="status-badge ${reconnectNeeded ? "badge-warn" : "badge-ok"}">
          ${escapeHTML(reconnectNeeded ? t("status_reconnect") : t("status_healthy"))}
        </span>
      </div>
      <div class="row">
        <span class="label">${escapeHTML(t("label_subscribers"))}</span>
        <span class="value">${status.subscriber_count ?? "—"}</span>
      </div>
      ${
        c.blocklist_sync_enabled && status.banned_user_count != null
          ? `<div class="row">
              <span class="label">${escapeHTML(t("label_banned_users"))}</span>
              <span class="value">${status.banned_user_count}</span>
            </div>`
          : ""
      }
      ${
        lastSyncRel
          ? `<div class="row">
              <span class="label">${escapeHTML(t("label_last_sync"))}</span>
              <span class="value muted">${escapeHTML(lastSyncRel)}</span>
            </div>`
          : ""
      }
    </div>

    ${
      reconnectNeeded
        ? `<button class="btn primary full-btn" type="button" data-action="reconnect">${escapeHTML(t("btn_reconnect"))}</button>`
        : ""
    }

    <h2 class="section-title">${escapeHTML(t("section_groups"))}</h2>
    <div class="card list-card" id="groups-list">
      ${
        groups
          .map((g) => {
            const pill = policyPill(g.policy);
            const meta = groupMembersMeta(g);
            return `
              <button class="list-item" type="button" data-chat-id="${g.chat_id}">
                <div class="list-main">
                  <span class="list-title">${escapeHTML(g.group_name || String(g.chat_id))}</span>
                  ${meta ? `<span class="list-sub">${escapeHTML(meta)}</span>` : ""}
                </div>
                <div class="list-end">
                  <span class="pill pill-${pill.tone}">${escapeHTML(pill.label)}</span>
                  <span class="chevron" aria-hidden="true">›</span>
                </div>
              </button>`;
          })
          .join("") || `<p class="empty-inline">${escapeHTML(t("no_groups"))}</p>`
      }
    </div>

    ${
      hasGroups
        ? `
      <h2 class="section-title">${escapeHTML(t("section_grace"))}</h2>
      <div class="card option-card" role="radiogroup" aria-label="${escapeHTML(t("section_grace"))}">
        ${GRACE_KEYS.map(([val, key]) => {
          const active = c.subscription_end_grace === val;
          return `
            <button class="option-row${active ? " active" : ""}" type="button" role="radio" aria-checked="${active}" data-grace="${val}">
              <span class="option-label">${escapeHTML(t(key))}</span>
              <span class="check" aria-hidden="true">${active ? "✓" : ""}</span>
            </button>`;
        }).join("")}
      </div>
      <p class="section-caption">${escapeHTML(t("grace_caption"))}</p>

      <h2 class="section-title">${escapeHTML(t("section_blocklist"))}</h2>
      <div class="card">
        <div class="toggle-row">
          <span class="toggle-label" id="blocklist-label">${escapeHTML(t("blocklist_label"))}</span>
          <button
            class="switch${c.blocklist_sync_enabled ? " on" : ""}"
            type="button"
            role="switch"
            aria-checked="${c.blocklist_sync_enabled}"
            aria-labelledby="blocklist-label"
            data-blocklist="${!c.blocklist_sync_enabled}"
          ><span class="switch-thumb"></span></button>
        </div>
      </div>
      <p class="section-caption">${escapeHTML(t("blocklist_caption"))}</p>
    `
        : ""
    }
  `;
  app.innerHTML = "";
  app.appendChild(el);
  if (scrollY > 0) window.scrollTo(0, scrollY);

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
      showApiError(err, "err_reconnect");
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
      const nextGrace = btn.dataset.grace;
      if (nextGrace === c.subscription_end_grace) return;
      setBusy(true);
      try {
        await api.updateGrace(nextGrace);
        patchCachedStatus((s) => {
          s.creator.subscription_end_grace = nextGrace;
        });
        hapticSelection();
        showToast(t("saved"));
        if (isCurrent()) renderLoaded(app, getCachedStatus() || status, isCurrent);
      } catch (err) {
        hapticNotify("error");
        showApiError(err, "err_update_grace");
        if (isCurrent()) setBusy(false);
      }
    });
  });

  const blocklistBtn = el.querySelector("[data-blocklist]");
  if (blocklistBtn) {
    blocklistBtn.addEventListener("click", async () => {
      const nextEnabled = blocklistBtn.dataset.blocklist === "true";
      setBusy(true);
      try {
        await api.updateBlocklist(nextEnabled);
        patchCachedStatus((s) => {
          s.creator.blocklist_sync_enabled = nextEnabled;
        });
        hapticNotify("success");
        showToast(t("saved"));
        if (isCurrent()) renderLoaded(app, getCachedStatus() || status, isCurrent);
      } catch (err) {
        hapticNotify("error");
        if (err instanceof ApiError && err.code === "missing_scopes") {
          const wantReconnect = await confirm(t("confirm_blocklist_scopes"));
          if (wantReconnect) {
            await startReconnect();
            return;
          }
        } else {
          showApiError(err, "err_update_blocklist");
        }
        if (isCurrent()) setBusy(false);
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
