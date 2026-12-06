const tg = window.Telegram && window.Telegram.WebApp;
const haptic = tg && tg.HapticFeedback;

export function hapticSelection() {
  haptic && haptic.selectionChanged && haptic.selectionChanged();
}

export function hapticImpact(style = "light") {
  haptic && haptic.impactOccurred && haptic.impactOccurred(style);
}

export function hapticNotify(type) {
  haptic && haptic.notificationOccurred && haptic.notificationOccurred(type);
}
