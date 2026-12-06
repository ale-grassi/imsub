const ERROR_MESSAGES = {
  invalid_init_data: "Your session expired. Close and reopen this from Telegram.",
  not_managed: "This group is no longer linked to your creator account.",
  not_owner: "You don't own this group.",
  not_registered: "No creator account linked yet.",
  missing_scopes: "Reconnect Twitch to grant the scopes needed for blocklist sync.",
  missing_bot_permission: "Grant the bot the 'Manage Tags' admin permission in this group first.",
  rate_limited: "Too many requests. Wait a moment and try again.",
};

export function showApiError(err, fallbackMessage) {
  const tg = window.Telegram && window.Telegram.WebApp;
  const code = err && err.code;
  const message = (code && ERROR_MESSAGES[code]) || fallbackMessage;
  if (tg && typeof tg.showAlert === "function") {
    tg.showAlert(message);
  } else {
    window.alert(message);
  }
}
