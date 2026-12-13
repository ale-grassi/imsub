import { beginMutation, endMutation } from "../api.js";

export function confirm(message) {
  beginMutation();
  return new Promise((resolve) => {
    const finish = (ok) => {
      endMutation();
      resolve(Boolean(ok));
    };
    const tg = window.Telegram && window.Telegram.WebApp;
    if (tg && typeof tg.showConfirm === "function") {
      tg.showConfirm(message, finish);
      return;
    }
    finish(window.confirm(message));
  });
}
