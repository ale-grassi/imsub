import {
  api,
  ApiError,
  beginMutation,
  endMutation,
  getCachedGroupHealth,
  getCachedStatus,
  invalidateCachedStatus,
  invalidateGroupHealth,
  patchCachedStatus,
} from "../api.js";
import { bindRadioGroupKeys, canCloseWebApp, closeWebApp, hasNativeBackButton } from "../app.js";
import { showApiError } from "../errors.js";
import { hapticNotify, hapticSelection } from "../haptics.js";
import { initLanguage, t } from "../i18n.js";
import { showToast } from "../toast.js";
import { confirm } from "./confirm-dialog.js";
import {
  escapeHTML,
  GRACE_KEYS,
  graceLabel,
  groupMembersMeta,
  healthWarnings,
  renderSkeleton,
} from "./dashboard.js";

const POLICY_OPTIONS = [
  ["observe", "policy_observe", "policy_observe_desc"],
  ["grace_7d", "policy_grace_7d", "policy_grace_7d_desc"],
  ["kick", "policy_kick", "policy_kick_desc"],
];

const LANGUAGE_OPTIONS = [
  ["en", "English"],
  ["it", "Italiano"],
];

function backLinkHTML() {
  if (hasNativeBackButton()) return "";
  return `<a class="back" href="#/">‹ ${escapeHTML(t("back"))}</a>`;
}

function isGroupGoneError(err) {
  return err instanceof ApiError && (err.code === "not_managed" || err.code === "not_owner");
}

export async function renderGroupDetail(
  app,
  chatID,
  isCurrent = () => true,
  { force = false, silent = false } = {}
) {
  let status = !force ? getCachedStatus() : null;
  const hasVisibleContent = Boolean(app.querySelector(".page"));
  if (!status) {
    if (!(silent && hasVisibleContent)) {
      renderSkeleton(app);
    }
    try {
      status = await api.status({ force });
      if (!isCurrent()) return;
    } catch (err) {
      if (!isCurrent()) return;
      if (silent && hasVisibleContent) return;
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

  const cachedHealth = !force ? getCachedGroupHealth(chatID) : null;
  const viewState = {
    health: cachedHealth,
    healthStatus: cachedHealth ? "ok" : "loading",
    inFlight: false,
    activeSelector: null,
  };

  const rerender = (focusSelector = null) => {
    const latestStatus = getCachedStatus() || status;
    const latestGroup = (latestStatus.groups || []).find((g) => g.chat_id === chatID);
    if (!latestGroup) return;
    renderLoaded(app, latestGroup, latestStatus.creator, viewState, { rerender, reloadHealth }, isCurrent, focusSelector);
  };

  async function reloadHealth(forceCheck = false) {
    if (forceCheck) invalidateGroupHealth(chatID);
    viewState.healthStatus = "loading";
    if (isCurrent()) rerender();
    try {
      const fetched = await api.groupHealth(chatID, { force: forceCheck });
      if (!isCurrent()) return;
      viewState.health = fetched;
      viewState.healthStatus = "ok";
      rerender();
    } catch (err) {
      if (!isCurrent()) return;
      if (isGroupGoneError(err)) {
        invalidateCachedStatus();
        showApiError(err, "err_not_managed");
        window.location.hash = "#/";
        return;
      }
      viewState.health = null;
      viewState.healthStatus = "error";
      rerender();
    }
  }

  renderLoaded(app, group, status.creator, viewState, { rerender, reloadHealth }, isCurrent);

  if (!cachedHealth) {
    reloadHealth(force);
  }
}

function renderGroupError(app, err, chatID, isCurrent) {
  if (err instanceof ApiError && err.code === "invalid_init_data") {
    const showClose = canCloseWebApp();
    app.innerHTML = `
      <div class="empty-state error-state">
        <p class="empty-title">${escapeHTML(t("session_expired"))}</p>
        ${showClose ? `<button class="btn primary retry" type="button" data-action="close-app">${escapeHTML(t("close"))}</button>` : ""}
      </div>`;
    const closeBtn = app.querySelector('[data-action="close-app"]');
    if (closeBtn) closeBtn.addEventListener("click", closeWebApp);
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
    renderGroupDetail(app, chatID, isCurrent, { force: true });
  });
}

function renderHealthBlock(healthStatus, health) {
  if (healthStatus === "loading") {
    return `
      <div class="health-bar health-loading" role="status">
        <span>${escapeHTML(t("health_checking"))}</span>
      </div>`;
  }
  if (healthStatus === "error") {
    return `
      <div class="health-bar health-error" role="status">
        <span>⚠️ ${escapeHTML(t("health_failed"))}</span>
        <button class="inline-action-btn" type="button" data-action="recheck-health">${escapeHTML(t("retry"))}</button>
      </div>`;
  }
  const warnings = healthWarnings(health);
  if (warnings.length === 0) {
    return `
      <div class="health-bar health-ok" role="status">
        <span>✓ ${escapeHTML(t("health_ok"))}</span>
        <button class="inline-action-btn" type="button" data-action="recheck-health">${escapeHTML(t("btn_recheck"))}</button>
      </div>`;
  }
  return `
    <div class="warning-card" role="alert">
      <div class="warning-header">
        <div class="warning-title">⚠️ ${escapeHTML(t("section_health"))}</div>
        <button class="inline-action-btn" type="button" data-action="recheck-health">${escapeHTML(t("btn_recheck"))}</button>
      </div>
      <ul class="warning-list">
        ${warnings.map((w) => `<li>${escapeHTML(w)}</li>`).join("")}
      </ul>
      <p class="warning-hint">${escapeHTML(t("health_fix_hint"))}</p>
    </div>`;
}

function renderLoaded(app, group, creator, viewState, { rerender, reloadHealth }, isCurrent, focusSelector = null) {
  const scrollY = window.scrollY;
  const creatorDefaultLabel = graceLabel(creator ? creator.subscription_end_grace : "off");
  const missingTagPerm = Boolean(viewState.health && !viewState.health.can_manage_tags);
  const currentPolicy = group.policy === "observe_warn" ? "observe" : group.policy;
  const membersMeta = groupMembersMeta(group);
  const disableTagSwitch = missingTagPerm && !group.member_tag_sync_enabled;
  const joinAlertsEnabled = group.admin_join_alerts_enabled !== false;

  const el = document.createElement("div");
  el.className = "page";
  el.innerHTML = `
    ${backLinkHTML()}
    <header class="page-header">
      <h1>${escapeHTML(group.group_name || String(group.chat_id))}</h1>
      ${membersMeta ? `<p class="header-sub">${escapeHTML(membersMeta)}</p>` : ""}
    </header>

    ${renderHealthBlock(viewState.healthStatus, viewState.health)}

    <h2 class="section-title">${escapeHTML(t("section_policy"))}</h2>
    <div class="card option-card" role="radiogroup" aria-label="${escapeHTML(t("section_policy"))}">
      ${POLICY_OPTIONS.map(([val, labelKey, descKey]) => {
        const active = currentPolicy === val;
        return `
          <button class="option-row${active ? " active" : ""}" type="button" role="radio" aria-checked="${active}" data-policy="${val}">
            <span class="option-text">
              <span class="option-label">${escapeHTML(t(labelKey))}</span>
              <span class="option-desc">${escapeHTML(t(descKey))}</span>
            </span>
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
          ${disableTagSwitch ? 'disabled aria-disabled="true" data-perm-locked="true"' : ""}
        ><span class="switch-thumb"></span></button>
      </div>
      ${
        missingTagPerm
          ? `<div class="inline-hint warn-hint">⚠️ ${escapeHTML(t("member_tags_missing_perm"))}</div>`
          : ""
      }
    </div>
    <p class="section-caption">${escapeHTML(t("member_tags_caption"))}</p>

    <h2 class="section-title">${escapeHTML(t("section_join_alerts"))}</h2>
    <div class="card">
      <div class="toggle-row">
        <span class="toggle-label" id="join-alerts-label">${escapeHTML(t("join_alerts_label"))}</span>
        <button
          class="switch${joinAlertsEnabled ? " on" : ""}"
          type="button"
          role="switch"
          aria-checked="${joinAlertsEnabled}"
          aria-labelledby="join-alerts-label"
          data-join-alerts="${!joinAlertsEnabled}"
        ><span class="switch-thumb"></span></button>
      </div>
    </div>
    <p class="section-caption">${escapeHTML(t("join_alerts_caption"))}</p>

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
  bindRadioGroupKeys(el);
  if (scrollY > 0) window.scrollTo(0, scrollY);
  if (focusSelector) {
    const focusEl = el.querySelector(focusSelector);
    if (focusEl && !focusEl.disabled) focusEl.focus({ preventScroll: true });
  }

  const applyBusyState = (busy, activeSelector = null) => {
    viewState.inFlight = busy;
    viewState.activeSelector = busy ? activeSelector : null;
    const root = app.querySelector(".page") || el;
    const activeBtn = busy && activeSelector ? root.querySelector(activeSelector) : null;
    root.querySelectorAll("button").forEach((b) => {
      if (b.dataset.permLocked === "true") {
        b.disabled = true;
        return;
      }
      b.disabled = busy;
      b.classList.toggle("is-saving", busy && b === activeBtn);
    });
  };

  // Preserve in-flight lock and active button indicator if an async health check completes mid-mutation.
  if (viewState.inFlight) {
    applyBusyState(true, viewState.activeSelector);
  }

  const recheckBtn = el.querySelector('[data-action="recheck-health"]');
  if (recheckBtn) {
    recheckBtn.addEventListener("click", () => {
      if (viewState.inFlight) return;
      hapticSelection();
      reloadHealth(true);
    });
  }

  const updateCachedGroup = (mutator) => {
    patchCachedStatus((s) => {
      const target = (s.groups || []).find((g) => g.chat_id === group.chat_id);
      if (target) mutator(target);
    });
  };

  const handleMutationError = (err, fallbackKey) => {
    viewState.inFlight = false;
    viewState.activeSelector = null;
    hapticNotify("error");
    showApiError(err, fallbackKey);
    if (isGroupGoneError(err)) {
      invalidateCachedStatus();
      window.location.hash = "#/";
      return;
    }
    if (isCurrent()) rerender();
  };

  el.querySelectorAll("[data-policy]").forEach((btn) => {
    btn.addEventListener("click", async () => {
      const nextPolicy = btn.dataset.policy;
      if (viewState.inFlight || nextPolicy === currentPolicy) return;
      if (nextPolicy === "kick" || nextPolicy === "grace_7d") {
        const untracked = typeof group.untracked_count === "number" ? group.untracked_count : 0;
        let msg;
        if (nextPolicy === "kick") {
          msg = untracked > 0 ? t("confirm_policy_kick_count", { count: untracked }) : t("confirm_policy_kick");
        } else {
          msg = untracked > 0 ? t("confirm_policy_grace_count", { count: untracked }) : t("confirm_policy_grace");
        }
        const ok = await confirm(msg);
        if (!ok || !isCurrent()) return;
      }
      const sel = `[data-policy="${nextPolicy}"]`;
      applyBusyState(true, sel);
      beginMutation();
      try {
        await api.updateGroupPolicy(group.chat_id, nextPolicy);
        updateCachedGroup((g) => {
          g.policy = nextPolicy;
        });
        viewState.inFlight = false;
        viewState.activeSelector = null;
        hapticSelection();
        showToast(t("saved"));
        if (isCurrent()) rerender(sel);
      } catch (err) {
        handleMutationError(err, "err_update_policy");
      } finally {
        endMutation();
      }
    });
  });

  el.querySelectorAll("[data-language]").forEach((btn) => {
    btn.addEventListener("click", async () => {
      const nextLang = btn.dataset.language;
      if (viewState.inFlight || nextLang === group.language) return;
      const sel = `[data-language="${nextLang}"]`;
      applyBusyState(true, sel);
      beginMutation();
      try {
        await api.updateGroupLanguage(group.chat_id, nextLang);
        updateCachedGroup((g) => {
          g.language = nextLang;
        });
        viewState.inFlight = false;
        viewState.activeSelector = null;
        hapticSelection();
        showToast(t("saved"));
        if (isCurrent()) rerender(sel);
      } catch (err) {
        handleMutationError(err, "err_update_language");
      } finally {
        endMutation();
      }
    });
  });

  el.querySelectorAll("[data-grace]").forEach((btn) => {
    btn.addEventListener("click", async () => {
      const nextGrace = btn.dataset.grace;
      if (viewState.inFlight || nextGrace === (group.subscription_end_grace || "")) return;
      const sel = `[data-grace="${nextGrace}"]`;
      applyBusyState(true, sel);
      beginMutation();
      try {
        await api.updateGroupGrace(group.chat_id, nextGrace);
        updateCachedGroup((g) => {
          g.subscription_end_grace = nextGrace;
        });
        viewState.inFlight = false;
        viewState.activeSelector = null;
        hapticSelection();
        showToast(t("saved"));
        if (isCurrent()) rerender(sel);
      } catch (err) {
        handleMutationError(err, "err_update_grace");
      } finally {
        endMutation();
      }
    });
  });

  const memberTagsBtn = el.querySelector("[data-member-tags]");
  if (memberTagsBtn) {
    memberTagsBtn.addEventListener("click", async () => {
      if (viewState.inFlight || memberTagsBtn.disabled) return;
      const nextEnabled = memberTagsBtn.dataset.memberTags === "true";
      const sel = "[data-member-tags]";
      applyBusyState(true, sel);
      beginMutation();
      try {
        await api.updateGroupMemberTags(group.chat_id, nextEnabled);
        updateCachedGroup((g) => {
          g.member_tag_sync_enabled = nextEnabled;
        });
        viewState.inFlight = false;
        viewState.activeSelector = null;
        hapticNotify("success");
        showToast(t("saved"));
        if (isCurrent()) rerender(sel);
      } catch (err) {
        handleMutationError(err, "err_update_tags");
      } finally {
        endMutation();
      }
    });
  }

  const joinAlertsBtn = el.querySelector("[data-join-alerts]");
  if (joinAlertsBtn) {
    joinAlertsBtn.addEventListener("click", async () => {
      if (viewState.inFlight) return;
      const nextEnabled = joinAlertsBtn.dataset.joinAlerts === "true";
      const sel = "[data-join-alerts]";
      applyBusyState(true, sel);
      beginMutation();
      try {
        await api.updateGroupJoinAlerts(group.chat_id, nextEnabled);
        updateCachedGroup((g) => {
          g.admin_join_alerts_enabled = nextEnabled;
        });
        viewState.inFlight = false;
        viewState.activeSelector = null;
        hapticNotify("success");
        showToast(t("saved"));
        if (isCurrent()) rerender(sel);
      } catch (err) {
        handleMutationError(err, "err_update_join_alerts");
      } finally {
        endMutation();
      }
    });
  }

  el.querySelectorAll("[data-unregister]").forEach((btn) => {
    btn.addEventListener("click", async () => {
      if (viewState.inFlight) return;
      const action = btn.dataset.unregister;
      let message;
      if (action === "kick_tracked_members") {
        const tracked = typeof group.tracked_count === "number" ? group.tracked_count : 0;
        message =
          tracked > 0 ? t("confirm_unlink_kick_count", { count: tracked }) : t("confirm_unlink_kick");
      } else {
        message = t("confirm_unlink_keep");
      }
      const ok = await confirm(message);
      if (!ok || !isCurrent()) return;
      applyBusyState(true, `[data-unregister="${action}"]`);
      beginMutation();
      try {
        await api.unregisterGroup(group.chat_id, action);
        viewState.inFlight = false;
        viewState.activeSelector = null;
        invalidateCachedStatus();
        hapticNotify("success");
        showToast(t("toast_unlinked"));
        window.location.hash = "#/";
      } catch (err) {
        handleMutationError(err, "err_unlink");
      } finally {
        endMutation();
      }
    });
  });
}
