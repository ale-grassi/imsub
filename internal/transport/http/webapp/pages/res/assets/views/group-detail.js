import { api, ApiError, getCachedStatus, invalidateCachedStatus, patchCachedStatus } from "../api.js";
import { hasNativeBackButton } from "../app.js";
import { showApiError } from "../errors.js";
import { hapticNotify, hapticSelection } from "../haptics.js";
import { initLanguage, t } from "../i18n.js";
import { showToast } from "../toast.js";
import { confirm } from "./confirm-dialog.js";
import { escapeHTML, GRACE_KEYS, graceLabel, renderSkeleton } from "./dashboard.js";

const POLICY_OPTIONS = [
  ["observe", "policy_observe", "policy_observe_desc"],
  ["grace_7d", "policy_grace_7d", "policy_grace_7d_desc"],
  ["kick", "policy_kick", "policy_kick_desc"],
];

const LANGUAGE_OPTIONS = [
  ["en", "English"],
  ["it", "Italiano"],
];

function healthWarnings(health) {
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

function backLinkHTML() {
  if (hasNativeBackButton()) return "";
  return `<a class="back" href="#/">‹ ${escapeHTML(t("back"))}</a>`;
}

export async function renderGroupDetail(app, chatID, isCurrent = () => true) {
  let status = getCachedStatus();
  if (!status) {
    renderSkeleton(app);
    try {
      status = await api.status();
      if (!isCurrent()) return;
    } catch (err) {
      if (!isCurrent()) return;
      renderGroupError(app, err, chatID, isCurrent);
      return;
    }
  }
  initLanguage(status.language);

  const group = (status.groups || []).find((g) => g.chat_id === chatID);
  if (!group) {
    app.innerHTML = `
      <div class="page">
        ${backLinkHTML()}
        <div class="empty-state"><p class="empty-title">${escapeHTML(t("group_not_found"))}</p></div>
      </div>`;
    return;
  }

  let liveHealth = null;
  const rerender = () => {
    const latestStatus = getCachedStatus() || status;
    const latestGroup = (latestStatus.groups || []).find((g) => g.chat_id === chatID);
    if (!latestGroup) return;
    renderLoaded(app, latestGroup, latestStatus.creator, liveHealth, rerender, isCurrent);
  };

  renderLoaded(app, group, status.creator, liveHealth, rerender, isCurrent);

  // Fetch live Telegram permissions/privacy health asynchronously without blocking initial render.
  try {
    const fetched = await api.groupHealth(chatID);
    if (!isCurrent()) return;
    liveHealth = fetched;
    rerender();
  } catch {
    // Non-fatal: settings still work even if live Telegram health check is unavailable.
  }
}

function renderGroupError(app, err, chatID, isCurrent) {
  if (err instanceof ApiError && err.code === "invalid_init_data") {
    app.innerHTML = `
      <div class="empty-state error-state">
        <p class="empty-title">${escapeHTML(t("session_expired"))}</p>
      </div>`;
    return;
  }
  app.innerHTML = `
    <div class="page">
      ${backLinkHTML()}
      <div class="empty-state error-state">
        <p class="empty-title">${escapeHTML(t("load_group_failed"))}</p>
        <button class="btn primary retry" type="button">${escapeHTML(t("retry"))}</button>
      </div>
    </div>`;
  app.querySelector(".retry").addEventListener("click", () => {
    invalidateCachedStatus();
    renderGroupDetail(app, chatID, isCurrent);
  });
}

function renderLoaded(app, group, creator, health, rerender, isCurrent) {
  const scrollY = window.scrollY;
  const creatorDefaultLabel = graceLabel(creator ? creator.subscription_end_grace : "off");
  const warnings = healthWarnings(health);
  const missingTagPerm = Boolean(health && !health.can_manage_tags);
  const currentPolicy = group.policy === "observe_warn" ? "observe" : group.policy;

  const el = document.createElement("div");
  el.className = "page";
  el.innerHTML = `
    ${backLinkHTML()}
    <header class="page-header">
      <h1>${escapeHTML(group.group_name || String(group.chat_id))}</h1>
    </header>

    ${
      warnings.length > 0
        ? `
      <div class="warning-card" role="alert">
        <div class="warning-title">⚠️ ${escapeHTML(t("section_health"))}</div>
        <ul class="warning-list">
          ${warnings.map((w) => `<li>${escapeHTML(w)}</li>`).join("")}
        </ul>
      </div>`
        : ""
    }

    <h2 class="section-title">${escapeHTML(t("section_policy"))}</h2>
    <div class="card option-card" role="radiogroup" aria-label="${escapeHTML(t("section_policy"))}">
      ${POLICY_OPTIONS.map(([val, labelKey, descKey]) => {
        const active = currentPolicy === val;
        return `
          <button class="option-row${active ? " active" : ""}" type="button" role="radio" aria-checked="${active}" data-policy="${val}">
            <div class="option-text">
              <span class="option-label">${escapeHTML(t(labelKey))}</span>
              <span class="option-desc">${escapeHTML(t(descKey))}</span>
            </div>
            <span class="check" aria-hidden="true">${active ? "✓" : ""}</span>
          </button>`;
      }).join("")}
    </div>
    <p class="section-caption">${escapeHTML(t("policy_caption"))}</p>

    <h2 class="section-title">${escapeHTML(t("section_language"))}</h2>
    <div class="card segment-card" role="radiogroup" aria-label="${escapeHTML(t("section_language"))}">
      ${LANGUAGE_OPTIONS.map(([val, label]) => {
        const active = group.language === val;
        return `<button class="segment-btn${active ? " active" : ""}" type="button" role="radio" aria-checked="${active}" data-language="${val}">${escapeHTML(label)}</button>`;
      }).join("")}
    </div>
    <p class="section-caption">${escapeHTML(t("language_caption"))}</p>

    <h2 class="section-title">${escapeHTML(t("section_member_tags"))}</h2>
    <div class="card">
      <div class="toggle-row">
        <span class="toggle-label" id="tags-label">${escapeHTML(t("member_tags_label"))}</span>
        <button
          class="switch${group.member_tag_sync_enabled ? " on" : ""}"
          type="button"
          role="switch"
          aria-checked="${group.member_tag_sync_enabled}"
          aria-labelledby="tags-label"
          data-member-tags="${!group.member_tag_sync_enabled}"
        ><span class="switch-thumb"></span></button>
      </div>
      ${
        missingTagPerm
          ? `<div class="inline-hint warn-hint">⚠️ ${escapeHTML(t("member_tags_missing_perm"))}</div>`
          : ""
      }
    </div>
    <p class="section-caption">${escapeHTML(t("member_tags_caption"))}</p>

    <h2 class="section-title">${escapeHTML(t("section_group_grace"))}</h2>
    <div class="card option-card" role="radiogroup" aria-label="${escapeHTML(t("section_group_grace"))}">
      <button class="option-row${!group.subscription_end_grace ? " active" : ""}" type="button" role="radio" aria-checked="${!group.subscription_end_grace}" data-grace="">
        <span class="option-label">${escapeHTML(t("grace_inherit", { default: creatorDefaultLabel }))}</span>
        <span class="check" aria-hidden="true">${!group.subscription_end_grace ? "✓" : ""}</span>
      </button>
      ${GRACE_KEYS.map(([val, key]) => {
        const active = group.subscription_end_grace === val;
        return `
          <button class="option-row${active ? " active" : ""}" type="button" role="radio" aria-checked="${active}" data-grace="${val}">
            <span class="option-label">${escapeHTML(t(key))}</span>
            <span class="check" aria-hidden="true">${active ? "✓" : ""}</span>
          </button>`;
      }).join("")}
    </div>
    <p class="section-caption">${escapeHTML(t("group_grace_caption"))}</p>

    <h2 class="section-title">${escapeHTML(t("section_danger"))}</h2>
    <div class="card danger-card">
      <button class="danger-row" type="button" data-unregister="keep_members">${escapeHTML(t("btn_unlink_keep"))}</button>
      <button class="danger-row strong" type="button" data-unregister="kick_tracked_members">${escapeHTML(t("btn_unlink_kick"))}</button>
    </div>
  `;
  app.innerHTML = "";
  app.appendChild(el);
  if (scrollY > 0) window.scrollTo(0, scrollY);

  const setBusy = (busy) => {
    el.querySelectorAll("button").forEach((b) => {
      b.disabled = busy;
    });
  };

  const updateCachedGroup = (mutator) => {
    patchCachedStatus((s) => {
      const target = (s.groups || []).find((g) => g.chat_id === group.chat_id);
      if (target) mutator(target);
    });
  };

  el.querySelectorAll("[data-policy]").forEach((btn) => {
    btn.addEventListener("click", async () => {
      const nextPolicy = btn.dataset.policy;
      if (nextPolicy === currentPolicy) return;
      if (nextPolicy === "kick" || nextPolicy === "grace_7d") {
        const msg = nextPolicy === "kick" ? t("confirm_policy_kick") : t("confirm_policy_grace");
        const ok = await confirm(msg);
        if (!ok) return;
      }
      setBusy(true);
      try {
        await api.updateGroupPolicy(group.chat_id, nextPolicy);
        updateCachedGroup((g) => {
          g.policy = nextPolicy;
        });
        hapticSelection();
        showToast(t("saved"));
        if (isCurrent()) rerender();
      } catch (err) {
        hapticNotify("error");
        showApiError(err, "err_update_policy");
        if (isCurrent()) setBusy(false);
      }
    });
  });

  el.querySelectorAll("[data-language]").forEach((btn) => {
    btn.addEventListener("click", async () => {
      const nextLang = btn.dataset.language;
      if (nextLang === group.language) return;
      setBusy(true);
      try {
        await api.updateGroupLanguage(group.chat_id, nextLang);
        updateCachedGroup((g) => {
          g.language = nextLang;
        });
        hapticSelection();
        showToast(t("saved"));
        if (isCurrent()) rerender();
      } catch (err) {
        hapticNotify("error");
        showApiError(err, "err_update_language");
        if (isCurrent()) setBusy(false);
      }
    });
  });

  el.querySelectorAll("[data-grace]").forEach((btn) => {
    btn.addEventListener("click", async () => {
      const nextGrace = btn.dataset.grace;
      if (nextGrace === (group.subscription_end_grace || "")) return;
      setBusy(true);
      try {
        await api.updateGroupGrace(group.chat_id, nextGrace);
        updateCachedGroup((g) => {
          g.subscription_end_grace = nextGrace;
        });
        hapticSelection();
        showToast(t("saved"));
        if (isCurrent()) rerender();
      } catch (err) {
        hapticNotify("error");
        showApiError(err, "err_update_grace");
        if (isCurrent()) setBusy(false);
      }
    });
  });

  const memberTagsBtn = el.querySelector("[data-member-tags]");
  if (memberTagsBtn) {
    memberTagsBtn.addEventListener("click", async () => {
      const nextEnabled = memberTagsBtn.dataset.memberTags === "true";
      setBusy(true);
      try {
        await api.updateGroupMemberTags(group.chat_id, nextEnabled);
        updateCachedGroup((g) => {
          g.member_tag_sync_enabled = nextEnabled;
        });
        hapticNotify("success");
        showToast(t("saved"));
        if (isCurrent()) rerender();
      } catch (err) {
        hapticNotify("error");
        showApiError(err, "err_update_tags");
        if (isCurrent()) setBusy(false);
      }
    });
  }

  el.querySelectorAll("[data-unregister]").forEach((btn) => {
    btn.addEventListener("click", async () => {
      const action = btn.dataset.unregister;
      const message =
        action === "kick_tracked_members" ? t("confirm_unlink_kick") : t("confirm_unlink_keep");
      const ok = await confirm(message);
      if (!ok) return;
      setBusy(true);
      try {
        await api.unregisterGroup(group.chat_id, action);
        invalidateCachedStatus();
        hapticNotify("success");
        showToast(t("toast_unlinked"));
        window.location.hash = "#/";
      } catch (err) {
        hapticNotify("error");
        showApiError(err, "err_unlink");
        if (isCurrent()) setBusy(false);
      }
    });
  });
}
