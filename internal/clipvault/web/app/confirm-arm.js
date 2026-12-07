import { app } from './app-context.js';

const t = window.clipvaultI18n.t;
const armedButtons = new WeakMap();

// 破坏性操作的二次确认：首次点击进入确认态（按钮文案变更），超时自动复位；
// 确认态内再次点击才真正执行，执行中的错误以 toast 呈现。
export function armConfirm(button, confirmLabel, run) {
  const armed = armedButtons.get(button);
  if (armed) {
    armed();
    void run().catch(err => app.toast(err && err.message ? err.message : t('common.action_failed'), 'err'));
    return;
  }
  const content = Array.from(button.childNodes);
  const label = button.getAttribute('aria-label');
  const title = button.getAttribute('title');
  const reset = () => {
    clearTimeout(timer);
    armedButtons.delete(button);
    button.removeEventListener('blur', reset);
    button.removeEventListener('keydown', cancel);
    button.classList.remove('armed');
    button.replaceChildren(...content);
    if (label === null) button.removeAttribute('aria-label');
    else button.setAttribute('aria-label', label);
    if (title === null) button.removeAttribute('title');
    else button.setAttribute('title', title);
  };
  const cancel = event => {
    if (event.key !== 'Escape') return;
    event.preventDefault();
    event.stopPropagation();
    reset();
  };
  const timer = setTimeout(reset, 3000);
  armedButtons.set(button, reset);
  button.classList.add('armed');
  button.textContent = confirmLabel;
  button.setAttribute('aria-label', confirmLabel);
  button.setAttribute('title', confirmLabel);
  button.addEventListener('blur', reset);
  button.addEventListener('keydown', cancel);
}
