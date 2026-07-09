// Shared radio-group markup/patch helpers used by the grace, policy, and
// language pickers. A "radio group" here is a card of stacked options with
// role="radiogroup"/role="radio" semantics and a checkmark on the selected
// option, backed by data-role/data-value attributes rather than real <input>
// elements (Telegram Mini App webviews render custom buttons more reliably
// than native radio inputs styled to match the theme).

export function renderRadioGroup(dataRole, options, selectedValue, ariaLabel) {
  const items = options
    .map(([value, label]) => {
      const checked = value === selectedValue;
      return `<button type="button" class="radio-option" role="radio" aria-checked="${checked}" data-value="${value}">
        <span>${label}</span>
        <svg class="icon check" aria-hidden="true"><use href="#icon-check"/></svg>
      </button>`;
    })
    .join("");
  return `<div class="radio-group card" role="radiogroup" data-role="${dataRole}" aria-label="${ariaLabel}">${items}</div>`;
}

export function setActiveRadio(scope, dataRole, value) {
  const container = scope.querySelector(`.radio-group[data-role="${dataRole}"]`);
  if (!container) return;
  container.querySelectorAll(".radio-option").forEach((opt) => {
    opt.setAttribute("aria-checked", String(opt.dataset.value === value));
  });
}
