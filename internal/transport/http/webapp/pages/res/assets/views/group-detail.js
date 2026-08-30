import { api, ApiError } from "../api.js";
import { escapeHTML, GRACE_OPTIONS } from "./dashboard.js";
import { confirm } from "./confirm-dialog.js";

const POLICY_OPTIONS = [
  ["observe", "Observe only"],
  ["observe_warn", "Observe + warn"],
  ["grace_7d", "Grace week, then kick"],
  ["kick", "Kick immediately"],
];

const LANGUAGE_OPTIONS = [
  ["en", "English"],
  ["it", "Italiano"],
];

function graceLabel(value) {
  const found = GRACE_OPTIONS.find(([val]) => val === value);
  return found ? found[1] : GRACE_OPTIONS[0][1];
}

export async function renderGroupDetail(app, chatID) {
  app.innerHTML = `<div class="loading" role="status">Loading…</div>`;
  try {
    const status = await api.status();
    const group = (status.groups || []).find((g) => g.chat_id === chatID);
    if (!group) {
      app.innerHTML = `<div class="empty"><p>Group not found.</p></div>`;
      return;
    }
    renderLoaded(app, group, status.creator);
  } catch {
    app.innerHTML = `
      <div class="error">
        <p>Couldn't load this group.</p>
        <button class="retry" type="button">Retry</button>
      </div>`;
    app.querySelector(".retry").addEventListener("click", () => renderGroupDetail(app, chatID));
  }
}

function renderLoaded(app, group, creator) {
  const creatorDefaultLabel = graceLabel(creator ? creator.subscription_end_grace : "off");
  const el = document.createElement("div");
  el.innerHTML = `
    <a class="back" href="#/">‹ Back</a>
    <h1>${escapeHTML(group.group_name || String(group.chat_id))}</h1>

    <h2>Unverified-member policy</h2>
    <div class="card">
      ${POLICY_OPTIONS.map(
        ([val, label]) =>
          `<button class="btn${group.policy === val ? " active" : ""}" data-policy="${val}">${label}</button>`
      ).join("")}
    </div>

    <h2>Language</h2>
    <div class="card">
      ${LANGUAGE_OPTIONS.map(
        ([val, label]) =>
          `<button class="btn${group.language === val ? " active" : ""}" data-language="${val}">${label}</button>`
      ).join("")}
    </div>

    <h2>Member tags</h2>
    <div class="card">
      <div class="toggle-row">
        <span>Sync verified-member tags</span>
        <button class="btn${group.member_tag_sync_enabled ? " active" : ""}" data-member-tags="${!group.member_tag_sync_enabled}">
          ${group.member_tag_sync_enabled ? "On" : "Off"}
        </button>
      </div>
    </div>

    <h2>Subscription-end grace period</h2>
    <div class="card">
      <button class="btn${!group.subscription_end_grace ? " active" : ""}" data-grace="">Use creator default (${creatorDefaultLabel})</button>
      ${GRACE_OPTIONS.map(
        ([val, label]) =>
          `<button class="btn${group.subscription_end_grace === val ? " active" : ""}" data-grace="${val}">${label}</button>`
      ).join("")}
    </div>

    <h2>Danger zone</h2>
    <div class="card">
      <button class="btn danger" data-unregister="keep_members">Unlink group (keep members)</button>
      <button class="btn danger" data-unregister="kick_tracked_members">Unlink group and kick members</button>
    </div>
  `;
  app.innerHTML = "";
  app.appendChild(el);

  el.querySelectorAll("[data-policy]").forEach((btn) => {
    btn.addEventListener("click", async () => {
      try {
        await api.updateGroupPolicy(group.chat_id, btn.dataset.policy);
      } finally {
        renderGroupDetail(app, group.chat_id);
      }
    });
  });

  el.querySelectorAll("[data-language]").forEach((btn) => {
    btn.addEventListener("click", async () => {
      try {
        await api.updateGroupLanguage(group.chat_id, btn.dataset.language);
      } finally {
        renderGroupDetail(app, group.chat_id);
      }
    });
  });

  el.querySelectorAll("[data-grace]").forEach((btn) => {
    btn.addEventListener("click", async () => {
      try {
        await api.updateGroupGrace(group.chat_id, btn.dataset.grace);
      } finally {
        renderGroupDetail(app, group.chat_id);
      }
    });
  });

  const memberTagsBtn = el.querySelector("[data-member-tags]");
  if (memberTagsBtn) {
    memberTagsBtn.addEventListener("click", async () => {
      try {
        await api.updateGroupMemberTags(group.chat_id, memberTagsBtn.dataset.memberTags === "true");
      } finally {
        renderGroupDetail(app, group.chat_id);
      }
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
      try {
        await api.unregisterGroup(group.chat_id, action);
        window.location.hash = "#/";
      } catch (err) {
        if (!(err instanceof ApiError)) throw err;
        renderGroupDetail(app, group.chat_id);
      }
    });
  });
}
