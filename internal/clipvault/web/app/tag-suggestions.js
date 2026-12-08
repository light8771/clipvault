import { app } from './app-context.js';

export function bindTagSuggestions(input, list, choose) {
  let timer;
  let request;
  const clear = () => {
    clearTimeout(timer);
    request?.abort();
    list.replaceChildren();
    list.hidden = true;
  };

  input.addEventListener('input', event => {
    clear();
    if (event.isComposing) return;
    const name = input.value.trim();
    if (!name || Array.from(name).length > 50) return;
    const controller = new AbortController();
    request = controller;
    timer = setTimeout(async () => {
      try {
        const params = new URLSearchParams({ name, fuzzy: '1' });
        const response = await app.fetch('/api/v1/tags?' + params, { signal: controller.signal });
        if (!response.ok) return;
        const { tags } = await response.json();
        if (controller.signal.aborted) return;
        const candidates = tags.slice(0, 6);
        for (const tag of candidates) {
          const option = document.createElement('button');
          option.type = 'button';
          option.className = 'btn-export tag-option';
          option.textContent = tag.name;
          option.addEventListener('click', () => {
            clear();
            choose(tag);
          });
          list.append(option);
        }
        list.hidden = candidates.length === 0;
      } catch (_) {
        // Suggestions are optional; the input stays available after a failed request.
      }
    }, 180);
  });

  input.addEventListener('keydown', event => {
    if (event.isComposing || list.hidden) return;
    if (event.key === 'ArrowDown') {
      event.preventDefault();
      list.firstElementChild?.focus();
    }
    if (event.key === 'Escape') {
      event.preventDefault();
      event.stopPropagation();
      clear();
    }
  });
  list.addEventListener('keydown', event => {
    const options = Array.from(list.children);
    const current = options.indexOf(document.activeElement);
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      event.preventDefault();
      const next = current + (event.key === 'ArrowDown' ? 1 : -1);
      (options[next] || input).focus();
    } else if ((event.key === 'Enter' || event.key === ' ') && current >= 0) {
      event.preventDefault();
      options[current].click();
    } else if (event.key === 'Escape') {
      event.preventDefault();
      event.stopPropagation();
      clear();
      input.focus();
    }
  });

  return { clear };
}
