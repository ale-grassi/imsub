import { t } from "./i18n.js";

const KNOWN_ERROR_KEYS = new Set([
  "invalid_init_data",
  "not_managed",
  "not_owner",
  "not_registered",
  "missing_scopes",
  "missing_bot_permission",
  "rate_limited",
]);

export function showApiError(err, fallbackKey) {
  const tg = window.Telegram && window.Telegram.WebApp;
  const code = err && err.code;
  const message =
    code && KNOWN_ERROR_KEYS.has(code) ? t(`err_${code}`) : t(fallbackKey);
  if (tg && typeof tg.showAlert === "function") {
    tg.showAlert(message);
  } else {
    window.alert(message);
  }
}
