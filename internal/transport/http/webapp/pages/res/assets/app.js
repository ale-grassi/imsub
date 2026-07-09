import { renderDashboard } from "./views/dashboard.js";
import { renderGroupDetail } from "./views/group-detail.js";

const tg = window.Telegram && window.Telegram.WebApp;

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
    destructive_text_color: "--tg-theme-destructive-text-color",
  };
  for (const [key, cssVar] of Object.entries(map)) {
    if (params[key]) root.style.setProperty(cssVar, params[key]);
  }
}

function route() {
  const app = document.getElementById("app");
  const hash = window.location.hash.replace(/^#\/?/, "");
  const groupMatch = hash.match(/^groups\/(-?\d+)$/);

  if (groupMatch) {
    renderGroupDetail(app, Number(groupMatch[1]));
  } else {
    renderDashboard(app);
  }
}

function boot() {
  if (tg) {
    tg.ready();
    tg.expand();
    applyThemeParams();
    tg.onEvent("themeChanged", applyThemeParams);
  }
  route();
  window.addEventListener("hashchange", route);
}

boot();
