import assert from 'node:assert/strict';
import test from 'node:test';
import { readFileSync } from 'node:fs';

const read = name => readFileSync(new URL(name, import.meta.url), 'utf8');
const list = read('./app/history-list.js');
const tags = read('./app/history-tags.js');
const css = read('./history-tags.css');

test('历史卡片总是在正文和页脚之间保留同一标签行', () => {
  const body = list.indexOf('<div class="card-body">${bodyHTML}</div>');
  const tagRow = list.indexOf("${app.renderItemTags?.(it) || ''}");
  const foot = list.indexOf('<div class="card-foot">');
  assert.ok(body >= 0 && tagRow > body && foot > tagRow);
  assert.match(tags, /return `<div class="history-item-tags">\$\{tags\}<\/div>`/);
  assert.doesNotMatch(tags, /slice\(0,\s*3\)/);
  assert.doesNotMatch(tags, /item\.tags\.length\s*>\s*3/);
});

test('标签行是固定单行，溢出使用细而可发现的原生横向滚动条', () => {
  const row = css.match(/\.history-item-tags\s*\{([^}]*)\}/)?.[1] || '';
  assert.match(row, /height:\s*38px/);
  assert.match(row, /flex-wrap:\s*nowrap/);
  assert.match(row, /overflow-x:\s*auto/);
  assert.match(row, /overflow-y:\s*hidden/);
  assert.match(row, /scrollbar-width:\s*thin/);
  assert.match(row, /scrollbar-color:\s*var\(--card-border\)/);
  assert.doesNotMatch(css, /scrollbar-width:\s*none/);
  assert.doesNotMatch(css, /\.history-item-tags::-webkit-scrollbar\s*\{\s*display:\s*none/);
  assert.match(css, /\.history-item-tags::-webkit-scrollbar\s*\{\s*height:\s*6px/);
  assert.match(css, /\.history-item-tags::-webkit-scrollbar-thumb[^}]*background:\s*var\(--card-border\)/);

  const chip = css.match(/\.history-tag-chip\s*\{([^}]*)\}/)?.[1] || '';
  assert.match(chip, /flex:\s*0 0 auto/);
  assert.match(chip, /height:\s*22px/);
  assert.match(chip, /white-space:\s*nowrap/);
  assert.doesNotMatch(chip, /text-overflow:\s*ellipsis/);
});

test('溢出标签保留原生滚动和键盘焦点路径且不接管滚轮或指针', () => {
  assert.doesNotMatch(tags, /addEventListener\?\.\('wheel'/);
  assert.doesNotMatch(tags, /addEventListener\?\.\('pointerdown'/);
  assert.doesNotMatch(tags, /addEventListener\?\.\('pointermove'/);
  assert.doesNotMatch(tags, /addEventListener\?\.\('pointerup'/);
  assert.doesNotMatch(tags, /addEventListener\?\.\('pointercancel'/);
  assert.match(tags, /data-action="filter-tag"/);
  assert.match(css, /\.history-tag-chip:focus-visible/);
});
