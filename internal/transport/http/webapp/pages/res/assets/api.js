const BASE = "api";

export class ApiError extends Error {
  constructor(status, code) {
    super(code || "unknown_error");
    this.status = status;
    this.code = code || "unknown_error";
  }
}

async function request(path, opts = {}) {
  const tg = window.Telegram && window.Telegram.WebApp;
  const initData = tg ? tg.initData : "";
  const res = await fetch(BASE + path, {
    method: opts.method || "GET",
    cache: "no-store",
    headers: {
      "Content-Type": "application/json",
      "X-Telegram-Init-Data": initData || "",
    },
    body: opts.body ? JSON.stringify(opts.body) : undefined,
  });
  if (res.status === 204) return null;
  let body = null;
  try {
    body = await res.json();
  } catch {
    body = null;
  }
  if (!res.ok) {
    throw new ApiError(res.status, body && body.error);
  }
  return body;
}

export const api = {
  status: () => request("/status"),
  oauthStart: () => request("/oauth/start", { method: "POST" }),
  updateGroupPolicy: (chatID, policy) =>
    request(`/groups/${chatID}/policy`, { method: "PUT", body: { policy } }),
  updateGroupLanguage: (chatID, language) =>
    request(`/groups/${chatID}/language`, { method: "PUT", body: { language } }),
  updateGroupMemberTags: (chatID, enabled) =>
    request(`/groups/${chatID}/member-tags`, { method: "PUT", body: { enabled } }),
  updateGroupGrace: (chatID, grace) =>
    request(`/groups/${chatID}/grace`, { method: "PUT", body: { grace } }),
  unregisterGroup: (chatID, action) =>
    request(`/groups/${chatID}`, { method: "DELETE", body: { action } }),
  updateGrace: (grace) => request("/grace", { method: "PUT", body: { grace } }),
  updateBlocklist: (enabled) => request("/blocklist", { method: "PUT", body: { enabled } }),
};
