import { app } from './app-context.js';
import { armConfirm } from './confirm-arm.js';

const t = window.clipvaultI18n.t;

export function registerSettingsTags() {
  const get = id => document.getElementById(id);
  if (!get('tagManager')) return;
  const query = get('manageTagsQuery');
  const list = get('manageTagsList');
  const status = get('manageTagsStatus');
  const more = get('manageTagsMore');
  let currentQuery = '';
  let offset = 0;
  let revision = 0;
  let busy = false;

  function button(label, callback) {
    const node = document.createElement('button');
    node.type = 'button';
    node.className = 'btn-export';
    node.textContent = label;
    node.addEventListener('click', callback);
    return node;
  }

  async function load(append = false) {
    const active = ++revision;
    if (!append) {
      offset = 0;
      list.replaceChildren();
    }
    more.hidden = true;
    status.textContent = t('common.loading');
    try {
      const params = new URLSearchParams({ name: currentQuery, offset });
      const response = await app.protectedFetch('/api/v1/tags/manage?' + params);
      await app.requireOK(response, t('history.search_failed'));
      const data = await response.json();
      if (active !== revision) return;
      list.append(...data.tags.map(renderRow));
      offset += data.tags.length;
      status.textContent = offset ? '' : t('history.tags.no_match');
      more.hidden = !data.hasMore;
    } catch (error) {
      if (active === revision) status.textContent = error.message;
    }
  }

  async function change(tag, name, trigger) {
    if (busy) return;
    busy = true;
    trigger.disabled = true;
    const url = '/api/v1/tags/manage?id=' + tag.id;
    const options = name === null ? { method: 'DELETE' } : {
      method: 'PATCH', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ name })
    };
    try {
      const response = await app.protectedFetch(url, options);
      await app.requireOK(response, t(name === null ? 'common.delete_failed' : 'common.save_failed'));
      await load();
      query.focus();
    } catch (error) {
      if (error.code !== 'secondary_cancelled') status.textContent = error.message;
    } finally {
      trigger.disabled = false;
      busy = false;
    }
  }

  function renderRow(tag) {
    const row = document.createElement('div');
    row.className = 'history-tag-edit-row';
    const identity = document.createElement('div');
    identity.className = 'tag-manager-name';
    const name = document.createElement('a');
    name.className = 'tag-manager-link';
    name.href = '/?tag_id=' + encodeURIComponent(tag.id);
    name.textContent = tag.name;
    const count = document.createElement('span');
    count.className = 'export-desc';
    count.textContent = t('history.total_items', { count: tag.items });
    identity.append(name, count);
    const edit = button(t('common.edit'), () => openRename(row, tag));
    const remove = button(t('common.delete'), () => armConfirm(remove, t('groups.confirm_delete'), () => change(tag, null, remove)));
    edit.setAttribute('aria-label', t('common.edit') + ' · ' + tag.name);
    remove.setAttribute('aria-label', t('common.delete') + ' · ' + tag.name);
    row.append(identity, edit, remove);
    return row;
  }

  function openRename(row, tag) {
    const form = document.createElement('form');
    form.className = 'tag-input-row';
    const input = document.createElement('input');
    input.className = 'lock-input';
    input.type = 'text';
    input.value = tag.name;
    input.required = true;
    input.setAttribute('aria-label', t('history.tags.name'));
    const save = document.createElement('button');
    save.type = 'submit';
    save.className = 'lock-btn tag-submit';
    save.textContent = t('common.save');
    const cancel = button(t('common.cancel'), () => form.replaceWith(row));
    form.append(input, save, cancel);
    form.addEventListener('submit', event => {
      event.preventDefault();
      const name = input.value.trim();
      if (!name || Array.from(name).length > 50) {
        status.textContent = t('history.tags.invalid');
        return;
      }
      change(tag, name, save);
    });
    row.replaceWith(form);
    input.focus();
    input.select();
  }

  get('manageTagsSearch').addEventListener('submit', event => {
    event.preventDefault();
    currentQuery = query.value.trim();
    load();
  });
  more.addEventListener('click', () => load(true));
  app.loadManagedTags = load;
  app.clearManagedTags = () => {
    revision++;
    list.replaceChildren();
    status.textContent = '';
    more.hidden = true;
  };
}
