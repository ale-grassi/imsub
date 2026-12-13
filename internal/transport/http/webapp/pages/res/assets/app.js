import { initLanguage } from "./i18n.js";
import { renderDashboard } from "./views/dashboard.js";
import { renderGroupDetail } from "./views/group-detail.js";

const tg = window.Telegram && window.Telegram.WebApp;

export function hasNativeBackButton() {
  return Boolean(tg && tg.initData && tg.BackButton && typeof tg.BackButton.show === "function");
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

function route() {
  const app = document.getElementById("app");
  const hash = window.location.hash.replace(/^#\/?/, "");
  const groupMatch = hash.match(/^groups\/(-?\d+)$/);
  const seq = ++renderGen;
  const isCurrent = () => seq === renderGen;

  if (groupMatch) {
    syncBackButton(true);
    renderGroupDetail(app, Number(groupMatch[1]), isCurrent);
  } else {
    syncBackButton(false);
    renderDashboard(app, isCurrent);
  }
}

function boot() {
  initLanguage();
  if (tg) {
    tg.ready();
    tg.expand();
    applyThemeParams();
    tg.onEvent("themeChanged", applyThemeParams);
    if (tg.BackButton && typeof tg.BackButton.onClick === "function") {
      tg.BackButton.onClick(() => {
        window.location.hash = "#/";
      });
    }
  }
  route();
  window.addEventListener("hashchange", route);
}

boot();
