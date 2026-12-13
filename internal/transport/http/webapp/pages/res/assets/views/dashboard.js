import {
  api,
  ApiError,
  beginMutation,
  endMutation,
  getCachedStatus,
  invalidateCachedStatus,
  patchCachedStatus,
} from "../api.js";
import { bindRadioGroupKeys, canCloseWebApp, closeWebApp, openTelegramDeepLink } from "../app.js";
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

export function sanitizeBotUsername(raw) {
  if (typeof raw !== "string") return "";
  const trimmed = raw.trim().replace(/^@+/, "");
  return /^[A-Za-z0-9_]{3,64}$/.test(trimmed) ? trimmed : "";
}

export function healthWarnings(health) {
  if (!health) return [];
  const warnings = [];
  if (!health.is_admin) {
    warnings.push(t("health_not_admin"));
  } else {
    if (!health.can_invite_users) warnings.push(t("health_no_invite"));
    if (!health.can_restrict_members) warnings.push(t("health_no_restrict"));
  }
  if (health.is_public) warnings.push(t("health_public"));
  if (!health.join_by_request) warnings.push(t("health_no_join_request"));
  return warnings;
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

export function groupMembersMeta(g) {
  if (!g || typeof g.tracked_count !== "number") return "";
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

async function copyText(text) {
  if (navigator.clipboard && typeof navigator.clipboard.writeText === "function") {
    try {
      await navigator.clipboard.writeText(text);
      return true;
    } catch {
      // Fall through to execCommand fallback below.
    }
  }
  const ta = document.createElement("textarea");
  ta.value = text;
  ta.setAttribute("readonly", "");
  ta.style.position = "fixed";
  ta.style.opacity = "0";
  document.body.appendChild(ta);
  ta.select();
  let ok = false;
  try {
    ok = document.execCommand("copy");
  } catch {
    ok = false;
  }
  document.body.removeChild(ta);
  return ok;
}

export function renderSkeleton(app) {
  app.innerHTML = `
    <div class="skeleton-wrap" role="status" aria-label="${escapeHTML(t("loading"))}">
      <div class="skeleton skeleton-title"></div>
      <div class="skeleton skeleton-card"></div>
      <div class="skeleton skeleton-card"></div>
    </div>`;
}

export async function renderDashboard(
  app,
  isCurrent = () => true,
  { force = false, fromRefresh = false, silent = false } = {}
) {
  const cached = !force ? getCachedStatus() : null;
  if (cached) {
    initLanguage(cached.language);
    renderLoaded(app, cached, isCurrent);
    return;
  }
  const hasVisibleContent = Boolean(app.querySelector(".page"));
  if (!fromRefresh && !(silent && hasVisibleContent)) {
    renderSkeleton(app);
  }
  try {
    const status = await api.status({ force });
    if (!isCurrent()) return;
    initLanguage(status.language);
    renderLoaded(app, status, isCurrent);
    if (fromRefresh) {
      hapticSelection();
      showToast(t("toast_refreshed"));
    }
  } catch (err) {
    if (!isCurrent()) return;
    if (silent && hasVisibleContent) {
      return;
    }
    if (fromRefresh && hasVisibleContent) {
      hapticNotify("error");
      showToast(t("load_settings_failed"), "error");
      const refreshBtn = app.querySelector('[data-action="refresh"]');
      if (refreshBtn) {
        refreshBtn.classList.remove("spinning");
        refreshBtn.disabled = false;
      }
      return;
    }
    renderError(app, err, isCurrent);
  }
}

function renderError(app, err, isCurrent) {
  if (err instanceof ApiError && err.code === "not_registered") {
    const botUsername = sanitizeBotUsername(err.botUsername);
    app.innerHTML = `
      <div class="empty-state">
        <p class="empty-title">${escapeHTML(t("not_registered_title"))}</p>
        <p class="empty-body">${escapeHTML(t("not_registered_body"))}</p>
        ${
          botUsername
            ? `<button class="btn primary retry" type="button" data-action="open-setup">${escapeHTML(t("btn_open_creator_setup"))}</button>`
            : ""
        }
      </div>`;
    const setupBtn = app.querySelector('[data-action="open-setup"]');
    if (setupBtn && botUsername) {
      setupBtn.addEventListener("click", () => {
        openTelegramDeepLink(`https://t.me/${botUsername}?start=creator`);
      });
    }
    return;
  }
  if (err instanceof ApiError && err.code === "invalid_init_data") {
    const showClose = canCloseWebApp();
    app.innerHTML = `
      <div class="empty-state error-state">
        <p class="empty-title">${escapeHTML(t("session_expired"))}</p>
        ${showClose ? `<button class="btn primary retry" type="button" data-action="close-app">${escapeHTML(t("close"))}</button>` : ""}
      </div>`;
    const closeBtn = app.querySelector('[data-action="close-app"]');
    if (closeBtn) {
      closeBtn.addEventListener("click", closeWebApp);
    }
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
  const botUsername = sanitizeBotUsername(status.bot_username);
  const subscriberDisplay =
    status.subscriber_count != null
      ? String(status.subscriber_count)
      : hasGroups
        ? t("subscribers_syncing")
        : "—";

  const el = document.createElement("div");
  el.className = "page";
  el.innerHTML = `
    <header class="page-header page-header-row">
      <h1>${escapeHTML(t("page_title"))}</h1>
      <button class="icon-btn" type="button" data-action="refresh" aria-label="${escapeHTML(t("btn_refresh"))}" title="${escapeHTML(t("btn_refresh"))}">↻</button>
    </header>

    ${status.is_degraded ? `<div class="banner" role="status">${escapeHTML(t("degraded_banner"))}</div>` : ""}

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
        <span class="value${status.subscriber_count == null ? " muted" : ""}">${escapeHTML(subscriberDisplay)}</span>
      </div>
      ${
        c.blocklist_sync_enabled && status.banned_user_count != null
          ? `<div class="row">
              <span class="label">${escapeHTML(t("label_banned_users"))}</span>
              <span class="value">${escapeHTML(String(status.banned_user_count))}</span>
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
        hasGroups
          ? groups
              .map((g) => {
                const pill = policyPill(g.policy);
                const meta = groupMembersMeta(g);
                return `
                  <button class="list-item" type="button" data-chat-id="${g.chat_id}">
                    <span class="list-main">
                      <span class="list-title-row">
                        <span class="list-title">${escapeHTML(g.group_name || String(g.chat_id))}</span>
                        <span class="attention-slot" data-health-slot="${g.chat_id}"></span>
                      </span>
                      ${meta ? `<span class="list-sub">${escapeHTML(meta)}</span>` : ""}
                    </span>
                    <span class="list-end">
                      <span class="pill pill-${pill.tone}">${escapeHTML(pill.label)}</span>
                      <span class="chevron" aria-hidden="true">›</span>
                    </span>
                  </button>`;
              })
              .join("") +
            (botUsername
              ? `<button class="link-row" type="button" data-action="link-group">${escapeHTML(t("btn_link_another_group"))}</button>`
              : "")
          : `<div class="onboarding-box">
              <p class="onboarding-title">${escapeHTML(t("onboarding_title"))}</p>
              <ol class="onboarding-steps">
                <li>${escapeHTML(t("onboarding_step_1"))}</li>
                <li>${escapeHTML(t("onboarding_step_2"))}</li>
              </ol>
              ${
                botUsername
                  ? `<button class="btn primary full-btn" type="button" data-action="link-group">${escapeHTML(t("btn_link_group"))}</button>`
                  : `<p class="empty-inline">${escapeHTML(t("no_groups"))}</p>`
              }
            </div>`
      }
    </div>

    ${
      hasGroups && botUsername
        ? `
      <h2 class="section-title">${escapeHTML(t("section_share"))}</h2>
      <div class="card">
        <div class="share-row">
          <code class="share-url">t.me/${escapeHTML(botUsername)}</code>
          <button class="share-copy-btn" type="button" data-action="copy-bot-link">${escapeHTML(t("btn_copy_link"))}</button>
        </div>
      </div>
      <p class="section-caption">${escapeHTML(t("share_caption"))}</p>
    `
        : ""
    }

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
  bindRadioGroupKeys(el);
  if (scrollY > 0) window.scrollTo(0, scrollY);

  let inFlight = false;
  const setBusy = (busy, activeBtn = null) => {
    inFlight = busy;
    el.querySelectorAll("button").forEach((b) => {
      b.disabled = busy;
      b.classList.toggle("is-saving", busy && b === activeBtn);
    });
  };

  const refreshBtn = el.querySelector('[data-action="refresh"]');
  if (refreshBtn) {
    refreshBtn.addEventListener("click", async () => {
      if (inFlight) return;
      refreshBtn.classList.add("spinning");
      refreshBtn.disabled = true;
      invalidateCachedStatus();
      await renderDashboard(app, isCurrent, { force: true, fromRefresh: true });
    });
  }

  const linkGroupBtn = el.querySelector('[data-action="link-group"]');
  if (linkGroupBtn && botUsername) {
    linkGroupBtn.addEventListener("click", () => {
      hapticSelection();
      openTelegramDeepLink(`https://t.me/${botUsername}?start=link`);
    });
  }

  const copyBotLinkBtn = el.querySelector('[data-action="copy-bot-link"]');
  if (copyBotLinkBtn && botUsername) {
    copyBotLinkBtn.addEventListener("click", async () => {
      const ok = await copyText(`https://t.me/${botUsername}`);
      if (ok) {
        hapticNotify("success");
        showToast(t("toast_copied"));
      } else {
        hapticNotify("error");
        showToast(t("err_copy_failed"), "error");
      }
    });
  }

  async function startReconnect(triggerBtn) {
    setBusy(true, triggerBtn);
    beginMutation();
    try {
      const { oauth_url } = await api.oauthStart();
      openExternalLink(oauth_url);
    } catch (err) {
      hapticNotify("error");
      showApiError(err, "err_reconnect");
    } finally {
      endMutation();
      if (isCurrent()) setBusy(false);
    }
  }

  const reconnectBtn = el.querySelector('[data-action="reconnect"]');
  if (reconnectBtn) {
    reconnectBtn.addEventListener("click", () => startReconnect(reconnectBtn));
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
      if (inFlight || nextGrace === c.subscription_end_grace) return;
      setBusy(true, btn);
      beginMutation();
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
      } finally {
        endMutation();
      }
    });
  });

  const blocklistBtn = el.querySelector("[data-blocklist]");
  if (blocklistBtn) {
    blocklistBtn.addEventListener("click", async () => {
      if (inFlight) return;
      const nextEnabled = blocklistBtn.dataset.blocklist === "true";
      let needsReconnectConfirm = false;
      setBusy(true, blocklistBtn);
      beginMutation();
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
          needsReconnectConfirm = true;
        } else {
          showApiError(err, "err_update_blocklist");
        }
        if (isCurrent()) setBusy(false);
      } finally {
        endMutation();
      }
      if (needsReconnectConfirm && isCurrent()) {
        const wantReconnect = await confirm(t("confirm_blocklist_scopes"));
        if (wantReconnect && isCurrent()) {
          await startReconnect(blocklistBtn);
        }
      }
    });
  }

  // Lazy non-blocking health probes for group rows: populates ⚠️ attention
  // indicators without delaying initial dashboard paint, and warms the 30s
  // health cache reused when opening Group Detail.
  for (const g of groups) {
    api
      .groupHealth(g.chat_id)
      .then((health) => {
        if (!isCurrent()) return;
        const warnings = healthWarnings(health);
        if (warnings.length === 0) return;
        const slot = el.querySelector(`[data-health-slot="${g.chat_id}"]`);
        if (slot) {
          slot.innerHTML = `<span class="attention-badge" role="img" aria-label="${escapeHTML(t("group_attention_aria"))}" title="${escapeHTML(warnings[0])}">⚠️</span>`;
        }
      })
      .catch(() => {
        // Non-fatal: row stays clean if Telegram health check is unavailable.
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
