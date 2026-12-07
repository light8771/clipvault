import { app } from './app-context.js';
import { armConfirm } from './confirm-arm.js';
import { bindTagSuggestions } from './tag-suggestions.js';

const t = window.clipvaultI18n.t;

export function registerHistoryTags() {
  const byID = id => document.getElementById(id);
  const finder = byID('findTagsDialog');
  const editor = byID('editTagsDialog');
  const findInput = byID('findTagName');
  const editInput = byID('editTagName');
  const findResults = byID('findTagsResults');
  const editResults = byID('editTagsResults');
  const findStatus = byID('findTagsStatus');
  const editStatus = byID('editTagStatus');
  const more = byID('moreTagsBtn');
  const clear = byID('clearTagBtn');
  const save = byID('saveTagBtn');
  const cancel = byID('cancelTagEditBtn');
  let findQuery;
  let findRequest;
  let openRevision = 0;
  let editItem;
  let editTagID = 0;
  let busy = false;
  const findSuggestions = bindTagSuggestions(findInput, byID('findTagSuggestions'), tag => selectTag(tag.id, tag.name));
  const editSuggestions = bindTagSuggestions(editInput, byID('editTagSuggestions'), tag => {
    editInput.value = tag.name;
    editInput.focus();
  });

  function button(label, onClick) {
    const element = document.createElement('button');
    element.type = 'button';
    element.className = 'btn-export';
    element.textContent = label;
    element.addEventListener('click', onClick);
    return element;
  }

  function renderTagFilter(name) {
    clear.textContent = name + ' ×';
    clear.title = t('history.clear_filter');
    clear.setAttribute('aria-label', t('history.clear_filter') + ' · ' + name);
    clear.hidden = false;
  }

  app.applyTagFilter = (id, name = t('history.tags.title')) => {
    app.currentTagID = id;
    renderTagFilter(name);
  };

  app.updateTagFilterLabel = items => {
    if (!app.currentTagID) return;
    for (const item of items) {
      const tag = item.tags?.find(entry => entry.id === app.currentTagID);
      if (tag) {
        renderTagFilter(tag.name);
        return;
      }
    }
  };

  function selectTag(id, name) {
    app.applyTagFilter(id, name);
    finder.close();
    app.resetSearch();
  }

  app.clearTagFilter = () => {
    app.currentTagID = 0;
    clear.hidden = true;
    clear.textContent = '';
    clear.removeAttribute('title');
    clear.removeAttribute('aria-label');
  };
  clear.addEventListener('click', () => {
    app.clearTagFilter();
    app.resetSearch();
  });

  byID('findTagsBtn').addEventListener('click', () => {
    findInput.value = '';
    findResults.replaceChildren();
    findStatus.textContent = '';
    more.hidden = true;
    finder.showModal();
    findInput.focus();
  });

  async function findTags(query, offset = 0) {
    findSuggestions.clear();
    findRequest?.abort();
    const request = new AbortController();
    findRequest = request;
    if (!offset) findResults.replaceChildren();
    more.hidden = true;
    findStatus.textContent = t('common.loading');
    const params = new URLSearchParams({ name: query.name, offset });
    if (query.fuzzy) params.set('fuzzy', '1');
    try {
      const response = await app.fetch('/api/v1/tags?' + params, { signal: request.signal });
      await app.requireOK(response, t('history.search_failed'));
      const data = await response.json();
      if (request.signal.aborted) return;
      for (const tag of data.tags) {
        const result = button(tag.name, () => selectTag(tag.id, tag.name));
        result.classList.add('tag-option');
        findResults.append(result);
      }
      findStatus.textContent = data.tags.length || offset ? '' : t('history.tags.no_match');
      more.hidden = !data.hasMore;
      findQuery = { ...query, offset: offset + data.tags.length };
    } catch (error) {
      if (!request.signal.aborted) findStatus.textContent = error.message;
    }
  }

  byID('findTagsForm').addEventListener('submit', event => {
    event.preventDefault();
    const name = validatedName(findInput, findStatus);
    if (name) findTags({ name, fuzzy: event.submitter?.value === 'fuzzy' });
  });
  more.addEventListener('click', () => findTags(findQuery, findQuery.offset));
  finder.addEventListener('close', () => {
    findRequest?.abort();
    findSuggestions.clear();
    findInput.value = '';
    findResults.replaceChildren();
  });

  function validatedName(input, status) {
    const name = input.value.trim();
    if (!name || Array.from(name).length > 50) {
      status.textContent = t('history.tags.invalid');
      return '';
    }
    return name;
  }

  function resetEditor() {
    editSuggestions.clear();
    editTagID = 0;
    editInput.value = '';
    editStatus.textContent = t('history.tags.limit');
    save.textContent = t('history.tags.add');
    cancel.hidden = true;
  }

  cancel.addEventListener('click', () => {
    resetEditor();
    editInput.focus();
  });

  async function openEditor(item) {
    if (!item || busy || editor.open) return;
    const revision = ++openRevision;
    try {
      const fetchTags = item.sensitive ? app.protectedFetch : app.fetch;
      const response = await fetchTags('/api/v1/items/tags?item_id=' + item.id);
      await app.requireOK(response, t('common.error'));
      const data = await response.json();
      if (revision !== openRevision) return;
      editItem = item;
      resetEditor();
      editor.showModal();
      renderEditor(data.tags || []);
      editInput.focus();
    } catch (error) {
      if (revision === openRevision && error.code !== 'secondary_cancelled') app.toast(error.message, 'err');
    }
  }

  function renderEditor(tags) {
    editResults.replaceChildren();
    for (const tag of tags) {
      const row = document.createElement('div');
      row.className = 'history-tag-edit-row';
      const name = document.createElement('span');
      name.textContent = tag.name;
      const edit = button(t('common.edit'), () => {
        editTagID = tag.id;
        editInput.value = tag.name;
        save.textContent = t('common.save');
        cancel.hidden = false;
        editInput.focus();
      });
      const remove = button(t('common.delete'), () => armConfirm(remove, t('groups.confirm_delete'), () => mutate(tag.id, null, remove)));
      edit.setAttribute('aria-label', t('common.edit') + ' · ' + tag.name);
      remove.setAttribute('aria-label', t('common.delete') + ' · ' + tag.name);
      row.append(name, edit, remove);
      editResults.append(row);
    }
  }

  async function mutate(tagID, name, trigger) {
    if (!editItem || busy) return;
    editSuggestions.clear();
    const item = editItem;
    const revision = openRevision;
    busy = true;
    trigger.disabled = true;
    try {
      const response = await app.fetch('/api/v1/items/tags', {
        method: 'PATCH',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ itemId: item.id, tagId: tagID, name })
      });
      await app.requireOK(response, t('common.save_failed'));
      app.search();
      const refreshed = await app.fetch('/api/v1/items/tags?item_id=' + item.id);
      await app.requireOK(refreshed, t('common.error'));
      const data = await refreshed.json();
      if (revision === openRevision && editor.open) {
        resetEditor();
        renderEditor(data.tags || []);
        editInput.focus();
      }
    } catch (error) {
      if (error.code === 'secondary_required') {
        app.expireSecondaryAuth();
        app.search();
      }
      if (revision === openRevision && editor.open) editStatus.textContent = error.message;
    } finally {
      trigger.disabled = false;
      busy = false;
    }
  }

  byID('editTagsForm').addEventListener('submit', event => {
    event.preventDefault();
    const name = validatedName(editInput, editStatus);
    if (name) mutate(editTagID, name, save);
  });
  editor.addEventListener('close', () => {
    openRevision++;
    editItem = null;
    resetEditor();
    editResults.replaceChildren();
  });

  app.clearTagViews = () => {
    openRevision++;
    findRequest?.abort();
    findSuggestions.clear();
    editSuggestions.clear();
    findResults.replaceChildren();
    editResults.replaceChildren();
    editor.close();
    finder.close();
    app.clearTagFilter();
  };

  app.selectTag = selectTag;
  app.openTagEditor = openEditor;

  app.renderItemTags = item => {
    if (!item.tags?.length) return '';
    const tags = item.tags.slice(0, 3).map(tag =>
      `<button type="button" class="history-tag-chip" data-action="filter-tag" data-tag-id="${Number(tag.id)}" title="${app.esc(tag.name)}">${app.esc(tag.name)}</button>`
    ).join('');
    const more = item.tags.length > 3 ? `<button type="button" class="history-tag-chip" data-action="edit-tags" data-item-id="${item.id}" aria-label="${app.esc(t('history.tags.edit'))}">+${item.tags.length - 3}</button>` : '';
    return `<div class="history-item-tags">${tags}${more}</div>`;
  };
  app.renderEditTagButton = item =>
    `<button type="button" class="ab exp" data-action="edit-tags" data-item-id="${item.id}" title="${app.esc(t('history.tags.edit'))}" aria-label="${app.esc(t('history.tags.edit'))}"><svg width="13" height="13" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" aria-hidden="true"><path d="M3 3h7l11 11-7 7L3 10V3z"/><path d="M7 7h.01"/></svg></button>`;
}
