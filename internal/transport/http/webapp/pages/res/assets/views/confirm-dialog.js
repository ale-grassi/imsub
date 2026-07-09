export function confirm(message) {
  return new Promise((resolve) => {
    const tg = window.Telegram && window.Telegram.WebApp;
    if (tg && typeof tg.showConfirm === "function") {
      tg.showConfirm(message, (ok) => resolve(!!ok));
      return;
    }
    resolve(window.confirm(message));
  });
}
