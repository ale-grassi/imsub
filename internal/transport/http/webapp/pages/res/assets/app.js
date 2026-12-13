import { hasActiveMutation, invalidateCachedStatus } from "./api.js";
import { initLanguage } from "./i18n.js";
import { renderDashboard } from "./views/dashboard.js";
import { renderGroupDetail } from "./views/group-detail.js";

const tg = typeof window !== "undefined" && window.Telegram && window.Telegram.WebApp;

export function hasNativeBackButton() {
  return Boolean(tg && tg.initData && tg.BackButton && typeof tg.BackButton.show === "function");
}

export function canCloseWebApp() {
  return Boolean(tg && typeof tg.close === "function");
}

export function closeWebApp() {
  if (tg && typeof tg.close === "function") {
    tg.close();
  }
}

export function openTelegramDeepLink(url, { close = true } = {}) {
  if (!url) return;
  if (tg && typeof tg.openTelegramLink === "function") {
    tg.openTelegramLink(url);
    if (close && typeof tg.close === "function") {
      tg.close();
    }
    return;
  }
  window.open(url, "_blank", "noopener,noreferrer");
}

export function bindRadioGroupKeys(root) {
  if (!root) return;
  root.querySelectorAll('[role="radiogroup"]').forEach((group) => {
    group.addEventListener("keydown", (e) => {
      const keys = ["ArrowDown", "ArrowRight", "ArrowUp", "ArrowLeft"];
      if (!keys.includes(e.key)) return;
      const radios = Array.from(group.querySelectorAll('[role="radio"]:not(:disabled)'));
      if (radios.length === 0) return;
      const currentIdx = radios.indexOf(document.activeElement);
      if (currentIdx === -1) return;
      e.preventDefault();
      const delta = e.key === "ArrowDown" || e.key === "ArrowRight" ? 1 : -1;
      const next = radios[(currentIdx + delta + radios.length) % radios.length];
      next.focus();
      next.click();
    });
  });
}

function applyThemeParams() {
  if (!tg) return;
  const root = document.documentElement;
  const params = tg.themeParams || {};
  const map = {
    bg_color: "--tg-theme-bg-color",
    text_color: "--tg-theme-text-color",
    hint_color: "--tg-theme-hint-color",
    link_color: "--tg-theme-link-color",
    button_color: "--tg-theme-button-color",
    button_text_color: "--tg-theme-button-text-color",
    secondary_bg_color: "--tg-theme-secondary-bg-color",
    section_bg_color: "--tg-theme-section-bg-color",
    section_separator_color: "--tg-theme-section-separator-color",
    accent_text_color: "--tg-theme-accent-text-color",
    subtitle_text_color: "--tg-theme-subtitle-text-color",
    destructive_text_color: "--tg-theme-destructive-text-color",
  };
  for (const [key, cssVar] of Object.entries(map)) {
    if (params[key]) root.style.setProperty(cssVar, params[key]);
  }
  if (typeof tg.setHeaderColor === "function") {
    try {
      tg.setHeaderColor("secondary_bg_color");
    } catch {
      // Older Telegram clients reject semantic color tokens.
    }
  }
  if (typeof tg.setBackgroundColor === "function") {
    try {
      tg.setBackgroundColor("secondary_bg_color");
    } catch {
      // Ignore on unsupported clients.
    }
  }
}

let renderGen = 0;

function syncBackButton(show) {
  if (!hasNativeBackButton()) return;
  if (show) {
    tg.BackButton.show();
  } else {
    tg.BackButton.hide();
  }
}

export function parseGroupRoute(rawHash, rawSearch = "", allowSearchFallback = false) {
  const hash = String(rawHash || "").replace(/^#\/?/, "").split(/[?&#]/)[0];
  const groupMatch = hash.match(/^groups\/(-?\d+)$/);
  if (groupMatch) {
    return Number(groupMatch[1]);
  }
  if (allowSearchFallback && rawSearch) {
    const param = new URLSearchParams(rawSearch).get("group");
    if (param && /^-?\d+$/.test(param)) {
      return Number(param);
    }
  }
  return null;
}

function route({ force = false, silent = false } = {}) {
  const app = document.getElementById("app");
  const chatID = parseGroupRoute(window.location.hash);
  const seq = ++renderGen;
  const isCurrent = () => seq === renderGen;

  if (chatID !== null) {
    syncBackButton(true);
    renderGroupDetail(app, chatID, isCurrent, { force, silent });
  } else {
    syncBackButton(false);
    renderDashboard(app, isCurrent, { force, silent });
  }
}

let lastResumeRefreshAt = 0;
const RESUME_REFRESH_COOLDOWN_MS = 2_000;

function handleAppResume() {
  if (document.hidden || hasActiveMutation()) return;
  const now = Date.now();
  if (now - lastResumeRefreshAt < RESUME_REFRESH_COOLDOWN_MS) return;
  lastResumeRefreshAt = now;
  invalidateCachedStatus({ keepHealth: true });
  route({ force: true, silent: true });
}

function boot() {
  initLanguage();
  if (tg) {
    tg.ready();
    tg.expand();
    applyThemeParams();
    tg.onEvent("themeChanged", applyThemeParams);
    if (typeof tg.onEvent === "function") {
      try {
        tg.onEvent("activated", handleAppResume);
      } catch {
        // Older Telegram WebApp SDK versions do not emit activated.
      }
    }
    if (tg.BackButton && typeof tg.BackButton.onClick === "function") {
      tg.BackButton.onClick(() => {
        window.location.hash = "#/";
      });
    }
  }
  // Normalize ?group=<chatID> launch URLs into the hash route after tg.ready()
  // has consumed tgWebAppData so resume refreshes stay on the group and Back
  // returns cleanly to the dashboard.
  if (parseGroupRoute(window.location.hash) === null) {
    const initialGroup = parseGroupRoute("", window.location.search, true);
    if (initialGroup !== null) {
      window.history.replaceState(null, "", `${window.location.pathname}#/groups/${initialGroup}`);
    }
  }
  document.addEventListener("visibilitychange", () => {
    if (!document.hidden) handleAppResume();
  });
  route();
  window.addEventListener("hashchange", () => route());
}

if (typeof window !== "undefined" && typeof document !== "undefined") {
  boot();
}
