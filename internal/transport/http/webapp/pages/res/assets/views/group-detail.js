import { api, ApiError } from "../api.js";
import { showApiError } from "../errors.js";
import { hapticNotify, hapticSelection } from "../haptics.js";
import { escapeHTML, GRACE_OPTIONS } from "./dashboard.js";
import { confirm } from "./confirm-dialog.js";

const POLICY_OPTIONS = [
  ["observe", "Allow"],
  ["grace_7d", "Remove after 7 days"],
  ["kick", "Remove now"],
];

const LANGUAGE_OPTIONS = [
  ["en", "English"],
  ["it", "Italiano"],
];

function graceLabel(value) {
  const found = GRACE_OPTIONS.find(([val]) => val === value);
  return found ? found[1] : GRACE_OPTIONS[0][1];
}

export async function renderGroupDetail(app, chatID, isCurrent = () => true) {
  app.innerHTML = `<div class="loading" role="status">Loading…</div>`;
  try {
    const status = await api.status();
    if (!isCurrent()) return;
    const group = (status.groups || []).find((g) => g.chat_id === chatID);
    if (!group) {
      app.innerHTML = `
        <a class="back" href="#/">‹ Back</a>
        <div class="empty"><p>Group not found.</p></div>`;
      return;
    }
    renderLoaded(app, group, status.creator, isCurrent);
  } catch (err) {
    if (!isCurrent()) return;
    if (err instanceof ApiError && err.code === "invalid_init_data") {
      app.innerHTML = `
        <div class="error">
          <p>Your session expired. Close and reopen this from Telegram.</p>
        </div>`;
      return;
    }
    app.innerHTML = `
      <a class="back" href="#/">‹ Back</a>
      <div class="error">
        <p>Couldn't load this group.</p>
        <button class="retry" type="button">Retry</button>
      </div>`;
    app.querySelector(".retry").addEventListener("click", () => renderGroupDetail(app, chatID, isCurrent));
  }
}

function renderLoaded(app, group, creator, isCurrent) {
  const creatorDefaultLabel = graceLabel(creator ? creator.subscription_end_grace : "off");
  const el = document.createElement("div");
  el.innerHTML = `
    <a class="back" href="#/">‹ Back</a>
    <h1>${escapeHTML(group.group_name || String(group.chat_id))}</h1>

    <h2>Unverified-member policy</h2>
    <div class="card">
      ${POLICY_OPTIONS.map(([val, label]) => {
        const active = group.policy === val || (val === "observe" && group.policy === "observe_warn");
        return `<button class="btn${active ? " active" : ""}" type="button" data-policy="${val}">${label}</button>`;
      }).join("")}
    </div>

    <h2>Language</h2>
    <div class="card">
      ${LANGUAGE_OPTIONS.map(
        ([val, label]) =>
          `<button class="btn${group.language === val ? " active" : ""}" type="button" data-language="${val}">${label}</button>`
      ).join("")}
    </div>

    <h2>Member tags</h2>
    <div class="card">
      <div class="toggle-row">
        <span>Sync verified-member tags</span>
        <button class="btn${group.member_tag_sync_enabled ? " active" : ""}" type="button" data-member-tags="${!group.member_tag_sync_enabled}">
          ${group.member_tag_sync_enabled ? "On" : "Off"}
        </button>
      </div>
    </div>

    <h2>Subscription-end grace period</h2>
    <div class="card">
      <button class="btn${!group.subscription_end_grace ? " active" : ""}" type="button" data-grace="">Use creator default (${escapeHTML(creatorDefaultLabel)})</button>
      ${GRACE_OPTIONS.map(
        ([val, label]) =>
          `<button class="btn${group.subscription_end_grace === val ? " active" : ""}" type="button" data-grace="${val}">${label}</button>`
      ).join("")}
    </div>

    <h2>Danger zone</h2>
    <div class="card">
      <button class="btn danger" type="button" data-unregister="keep_members">Unlink group (keep members)</button>
      <button class="btn danger" type="button" data-unregister="kick_tracked_members">Unlink group and kick members</button>
    </div>
  `;
  app.innerHTML = "";
  app.appendChild(el);

  const setBusy = (busy) => {
    el.querySelectorAll("button").forEach((b) => {
      b.disabled = busy;
    });
  };

  el.querySelectorAll("[data-policy]").forEach((btn) => {
    btn.addEventListener("click", async () => {
      const nextPolicy = btn.dataset.policy;
      const currentPolicy = group.policy === "observe_warn" ? "observe" : group.policy;
      if (nextPolicy === currentPolicy) return;
      if (nextPolicy === "kick" || nextPolicy === "grace_7d") {
        const msg =
          nextPolicy === "kick"
            ? "Switch policy to 'Remove now'? Unverified members will be removed immediately."
            : "Switch policy to 'Remove after 7 days'? Unverified members will be removed after 7 days.";
        const ok = await confirm(msg);
        if (!ok) return;
      }
      setBusy(true);
      try {
        await api.updateGroupPolicy(group.chat_id, nextPolicy);
        hapticSelection();
      } catch (err) {
        hapticNotify("error");
        showApiError(err, "Couldn't update group policy.");
      }
      if (isCurrent()) renderGroupDetail(app, group.chat_id, isCurrent);
    });
  });

  el.querySelectorAll("[data-language]").forEach((btn) => {
    btn.addEventListener("click", async () => {
      setBusy(true);
      try {
        await api.updateGroupLanguage(group.chat_id, btn.dataset.language);
        hapticSelection();
      } catch (err) {
        hapticNotify("error");
        showApiError(err, "Couldn't update group language.");
      }
      if (isCurrent()) renderGroupDetail(app, group.chat_id, isCurrent);
    });
  });

  el.querySelectorAll("[data-grace]").forEach((btn) => {
    btn.addEventListener("click", async () => {
      setBusy(true);
      try {
        await api.updateGroupGrace(group.chat_id, btn.dataset.grace);
        hapticSelection();
      } catch (err) {
        hapticNotify("error");
        showApiError(err, "Couldn't update group grace period.");
      }
      if (isCurrent()) renderGroupDetail(app, group.chat_id, isCurrent);
    });
  });

  const memberTagsBtn = el.querySelector("[data-member-tags]");
  if (memberTagsBtn) {
    memberTagsBtn.addEventListener("click", async () => {
      setBusy(true);
      try {
        await api.updateGroupMemberTags(group.chat_id, memberTagsBtn.dataset.memberTags === "true");
        hapticNotify("success");
      } catch (err) {
        hapticNotify("error");
        showApiError(err, "Couldn't update member tags.");
      }
      if (isCurrent()) renderGroupDetail(app, group.chat_id, isCurrent);
    });
  }

  el.querySelectorAll("[data-unregister]").forEach((btn) => {
    btn.addEventListener("click", async () => {
      const action = btn.dataset.unregister;
      const message =
        action === "kick_tracked_members"
          ? "Unlink this group and kick all tracked members? This cannot be undone."
          : "Unlink this group? Members will keep their current access until removed manually.";
      const ok = await confirm(message);
      if (!ok) return;
      setBusy(true);
      try {
        await api.unregisterGroup(group.chat_id, action);
        hapticNotify("success");
        window.location.hash = "#/";
      } catch (err) {
        hapticNotify("error");
        showApiError(err, "Couldn't unlink group.");
        if (isCurrent()) renderGroupDetail(app, group.chat_id, isCurrent);
      }
    });
  });
}
