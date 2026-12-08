import assert from 'node:assert/strict';
import test from 'node:test';

globalThis.window = {
  fetch: async () => { throw new Error('unexpected native fetch'); },
  location: { origin: 'http://localhost' },
  matchMedia: () => ({ matches: false }),
  clipvaultI18n: { t: key => key }
};

class FakeElement {
  constructor(tagName = 'div') {
    this.tagName = tagName.toUpperCase();
    this.children = [];
    this.childNodes = this.children;
    this.listeners = new Map();
    this.dataset = {};
    this.style = {};
    this.attributes = new Map();
    this.className = '';
    this.classList = {
      add: (...names) => {
        this.className = [...new Set((this.className + ' ' + names.join(' ')).trim().split(/\s+/).filter(Boolean))].join(' ');
      },
      remove: (...names) => {
        this.className = this.className.split(/\s+/).filter(name => name && !names.includes(name)).join(' ');
      },
      contains: name => this.className.split(/\s+/).includes(name)
    };
    this.textContent = '';
    this.value = '';
    this.hidden = false;
    this.disabled = false;
    this.open = false;
    this.scrollLeft = 0;
    this.scrollWidth = 0;
    this.clientWidth = 0;
  }
  addEventListener(type, listener) {
    if (!this.listeners.has(type)) this.listeners.set(type, []);
    this.listeners.get(type).push(listener);
  }
  removeEventListener(type, listener) {
    const listeners = this.listeners.get(type) || [];
    const index = listeners.indexOf(listener);
    if (index >= 0) listeners.splice(index, 1);
  }
  dispatch(type, event = {}) {
    event.type = type;
    event.target ||= this;
    event.preventDefault ||= () => { event.defaultPrevented = true; };
    event.stopPropagation ||= () => { event.propagationStopped = true; };
    for (const listener of [...(this.listeners.get(type) || [])]) listener(event);
    return event;
  }
  click() { this.dispatch('click'); }
  focus() { document.activeElement = this; }
  append(...nodes) {
    for (const node of nodes) {
      node.parentElement = this;
      this.children.push(node);
    }
  }
  appendChild(node) {
    this.append(node);
    return node;
  }
  replaceChildren(...nodes) {
    for (const node of this.children) node.parentElement = null;
    this.children.length = 0;
    this.append(...nodes);
  }
  setAttribute(name, value) { this.attributes.set(name, String(value)); }
  getAttribute(name) { return this.attributes.has(name) ? this.attributes.get(name) : null; }
  removeAttribute(name) { this.attributes.delete(name); }
  get firstElementChild() { return this.children[0] || null; }
  showModal() { this.open = true; }
  close() {
    if (!this.open) return;
    this.open = false;
    this.dispatch('close');
  }
  closest(selector) {
    let current = this;
    while (current) {
      if (selector.startsWith('.') && current.className.split(/\s+/).includes(selector.slice(1))) return current;
      current = current.parentElement;
    }
    return null;
  }
}

const elementIDs = [
  'findTagsDialog', 'editTagsDialog', 'findTagName', 'editTagName', 'findTagsResults', 'editTagsResults',
  'findTagsStatus', 'editTagStatus', 'moreTagsBtn', 'clearTagBtn', 'saveTagBtn', 'cancelTagEditBtn',
  'findTagsBtn', 'findTagsForm', 'editTagsForm', 'findTagSuggestions', 'editTagSuggestions'
];
const elements = new Map(elementIDs.map(id => [id, new FakeElement(id.includes('Dialog') ? 'dialog' : 'div')]));
globalThis.document = {
  activeElement: null,
  getElementById: id => elements.get(id) || null,
  createElement: tag => new FakeElement(tag)
};

const { app } = await import('./app/app-context.js');
const { registerTextUtils } = await import('./app/text-utils.js');
const { registerHistoryTags } = await import('./app/history-tags.js');
registerTextUtils();
registerHistoryTags();

const editor = elements.get('editTagsDialog');
const editInput = elements.get('editTagName');
const editResults = elements.get('editTagsResults');
const editStatus = elements.get('editTagStatus');
const editSuggestions = elements.get('editTagSuggestions');
const editForm = elements.get('editTagsForm');
const save = elements.get('saveTagBtn');

function ok(payload) {
  return { ok: true, status: 200, json: async () => payload };
}

async function flush(rounds = 12) {
  for (let i = 0; i < rounds; i++) await new Promise(setImmediate);
}

function installAPI(t, candidates, initialTags, refreshedTags, onPatch) {
  let patched = false;
  const bodies = [];
  app.fetch = async (url, init = {}) => {
    if (url.startsWith('/api/v1/tags?')) return ok({ tags: candidates });
    if (url === '/api/v1/items/tags?item_id=9') return ok({ tags: patched ? refreshedTags : initialTags });
    if (url === '/api/v1/items/tags' && init.method === 'PATCH') {
      patched = true;
      const body = JSON.parse(init.body);
      bodies.push(body);
      onPatch?.(body);
      return ok({ ok: true });
    }
    throw new Error('unexpected request: ' + url);
  };
  app.requireOK = async (response, fallback) => {
    if (response.ok) return response;
    throw new app.APIError('request_failed', fallback, response.status);
  };
  return bodies;
}

async function showSuggestions() {
  const originalSetTimeout = globalThis.setTimeout;
  globalThis.setTimeout = callback => { callback(); return 1; };
  try {
    editInput.dispatch('input', { isComposing: false });
  } finally {
    globalThis.setTimeout = originalSetTimeout;
  }
  await flush();
}

test('卡片标签行始终占位并渲染全部标签', () => {
  const tags = [
    { id: 1, name: '第一' },
    { id: 2, name: 'Second' },
    { id: 3, name: '第三<标签>' },
    { id: 4, name: '导入Import混合标签' }
  ];
  const html = app.renderItemTags({ id: 9, tags });
  assert.match(html, /^<div class="history-item-tags">/);
  assert.equal((html.match(/data-action="filter-tag"/g) || []).length, 4);
  assert.match(html, /导入Import混合标签/);
  assert.match(html, /第三&lt;标签&gt;/);
  assert.doesNotMatch(html, /\+1/);
  assert.equal(app.renderItemTags({ id: 9, tags: [] }), '<div class="history-item-tags"></div>');
});

test('点击编辑候选直接新增标签并刷新卡片和编辑器', async t => {
  const candidate = { id: 20, name: '导入Import混合标签' };
  const searches = [];
  app.search = () => searches.push('search');
  const bodies = installAPI(t, [candidate], [], [candidate]);
  await app.openTagEditor({ id: 9, recordType: 'content' });
  t.after(() => editor.close());

  editInput.value = 'Import混合';
  await showSuggestions();
  assert.equal(editSuggestions.children.length, 1);
  editSuggestions.children[0].click();
  await flush();

  assert.deepEqual(bodies, [{ itemId: 9, tagId: 0, name: candidate.name }]);
  assert.deepEqual(searches, ['search']);
  assert.equal(editResults.children.length, 1);
  assert.equal(editResults.children[0].children[0].textContent, candidate.name);
  assert.equal(editInput.value, '');
  assert.equal(save.disabled, false);
});

test('替换模式下键盘激活候选直接替换原标签', async t => {
  const original = { id: 11, name: '原标签' };
  const candidate = { id: 21, name: '替换Mixed标签' };
  const searches = [];
  app.search = () => searches.push('search');
  const bodies = installAPI(t, [candidate], [original], [candidate]);
  await app.openTagEditor({ id: 9, recordType: 'content' });
  t.after(() => editor.close());

  editResults.children[0].children[1].click();
  assert.equal(editInput.value, original.name);
  await showSuggestions();
  const option = editSuggestions.children[0];
  assert.equal(option.textContent, candidate.name);
  option.focus();
  editSuggestions.dispatch('keydown', { key: 'Enter' });
  await flush();

  assert.deepEqual(bodies, [{ itemId: 9, tagId: original.id, name: candidate.name }]);
  assert.deepEqual(searches, ['search']);
  assert.equal(editResults.children.length, 1);
  assert.equal(editResults.children[0].children[0].textContent, candidate.name);
});

test('手工提交仍走同一 mutation 且失败反馈保留在编辑器中', async t => {
  let fail = true;
  const searches = [];
  app.search = () => searches.push('search');
  installAPI(t, [], [], [], () => {});
  app.fetch = async (url, init = {}) => {
    if (url === '/api/v1/items/tags?item_id=9') return ok({ tags: [] });
    if (url === '/api/v1/items/tags' && init.method === 'PATCH') {
      if (fail) return { ok: false, status: 409, json: async () => ({}) };
      return ok({ ok: true });
    }
    if (url.startsWith('/api/v1/tags?')) return ok({ tags: [] });
    throw new Error('unexpected request: ' + url);
  };
  app.requireOK = async (response, fallback) => {
    if (response.ok) return response;
    throw new app.APIError('request_failed', fallback, response.status);
  };
  await app.openTagEditor({ id: 9, recordType: 'content' });
  t.after(() => editor.close());

  editInput.value = '手工Manual标签';
  editForm.dispatch('submit');
  await flush();
  assert.equal(editStatus.textContent, 'common.save_failed');
  assert.equal(editInput.value, '手工Manual标签');
  assert.deepEqual(searches, []);

  fail = false;
  editForm.dispatch('submit');
  await flush();
  assert.deepEqual(searches, ['search']);
  assert.equal(editInput.value, '');
});
