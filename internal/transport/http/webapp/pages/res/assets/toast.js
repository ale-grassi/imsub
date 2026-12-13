let hideTimer = null;

export function showToast(message, variant = "success") {
  const root = document.getElementById("toast-root");
  if (!root || !message) return;
  if (hideTimer) {
    clearTimeout(hideTimer);
    hideTimer = null;
  }
  root.innerHTML = "";
  const el = document.createElement("div");
  el.className = `toast toast-${variant}`;
  el.textContent = message;
  root.appendChild(el);
  requestAnimationFrame(() => {
    el.classList.add("visible");
  });
  hideTimer = setTimeout(() => {
    el.classList.remove("visible");
    hideTimer = setTimeout(() => {
      if (el.parentNode === root) root.removeChild(el);
    }, 220);
  }, 2100);
}
