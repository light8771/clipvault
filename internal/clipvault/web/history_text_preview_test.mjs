import assert from 'node:assert/strict';
import test from 'node:test';
import { readFileSync } from 'node:fs';

const translations = {};
globalThis.window = {
  fetch: async () => { throw new Error('unexpected native fetch'); },
  clipvaultI18n: {
    t: key => translations[key] ?? key
  }
};

const { app } = await import('./app/app-context.js');
const {
  TEXT_PREVIEW_MAX_UNITS,
  registerTextUtils,
  truncateUTF16,
  utf16PageBounds
} = await import('./app/text-utils.js');

registerTextUtils();

test('普通文本预览最多取 4096 个 UTF-16 单元且不拆代理对', () => {
  const exact = 'a'.repeat(TEXT_PREVIEW_MAX_UNITS);
  assert.deepEqual(truncateUTF16(exact, TEXT_PREVIEW_MAX_UNITS), { text: exact, truncated: false });

  const over = exact + 'b';
  const clipped = truncateUTF16(over, TEXT_PREVIEW_MAX_UNITS);
  assert.equal(clipped.text, exact);
  assert.equal(clipped.truncated, true);

  const completePair = 'a'.repeat(TEXT_PREVIEW_MAX_UNITS - 2) + '😀' + 'tail';
  assert.equal(truncateUTF16(completePair, TEXT_PREVIEW_MAX_UNITS).text.endsWith('😀'), true);

  const splitPair = 'a'.repeat(TEXT_PREVIEW_MAX_UNITS - 1) + '😀' + 'tail';
  const clippedPair = truncateUTF16(splitPair, TEXT_PREVIEW_MAX_UNITS);
  assert.equal(clippedPair.text, 'a'.repeat(TEXT_PREVIEW_MAX_UNITS - 1));
  assert.equal(clippedPair.truncated, true);
});

test('详情分页边界可拼回原文且不拆代理对', () => {
  const value = 'abc😀def';
  const bounds = utf16PageBounds(value, 4);
  const pages = bounds.slice(0, -1).map((start, index) => value.slice(start, bounds[index + 1]));
  assert.equal(pages.join(''), value);
  assert.ok(pages.every(page => page.length <= 4));
  assert.ok(pages.every(page => {
    const first = page.charCodeAt(0);
    const last = page.charCodeAt(page.length - 1);
    return !(first >= 0xDC00 && first <= 0xDFFF) && !(last >= 0xD800 && last <= 0xDBFF);
  }));
  assert.deepEqual(utf16PageBounds('', 4), [0, 0]);
});

test('3 行列表只渲染安全长度并保留截断提示和查看入口', () => {
  translations['history.text_preview_truncated'] = 'TRUNCATED';
  app.previewLines = 3;
  const result = app.textPreviewBody({ text: 'x'.repeat(TEXT_PREVIEW_MAX_UNITS + 1) }, '');
  assert.equal(result.showView, true);
  assert.match(result.html, /data-clamp="1" data-truncated="1"/);
  assert.match(result.html, /TRUNCATED/);
  assert.equal((result.html.match(/x/g) || []).length, TEXT_PREVIEW_MAX_UNITS);

  const safe = app.textPreviewBody({ text: 'safe <text>' }, '');
  assert.match(safe.html, /safe &lt;text&gt;/);
  assert.doesNotMatch(safe.html, /data-truncated/);
  assert.doesNotMatch(safe.html, /TRUNCATED/);
  delete translations['history.text_preview_truncated'];
});

test('0 行设置保持短文本原样，超长文本仍只限制字符串长度', () => {
  translations['history.text_preview_truncated'] = 'TRUNCATED';
  app.previewLines = 0;
  const short = app.textPreviewBody({ text: 'short text' }, '');
  assert.equal(short.showView, false);
  assert.match(short.html, /<pre class="open">short text<\/pre>/);

  const over = app.textPreviewBody({ text: 'y'.repeat(TEXT_PREVIEW_MAX_UNITS + 1) }, '');
  assert.equal(over.showView, true);
  assert.match(over.html, /data-truncated="1"/);
  assert.match(over.html, /TRUNCATED/);
  assert.equal((over.html.match(/y/g) || []).length, TEXT_PREVIEW_MAX_UNITS);
  delete translations['history.text_preview_truncated'];
});

test('截断文本即使放得下也不会被实测放行移除查看按钮', () => {
  function fittingPre(truncated) {
    const button = { removed: 0, remove() { this.removed++; } };
    return {
      button,
      scrollHeight: 10,
      clientHeight: 10,
      dataset: truncated ? { truncated: '1' } : {},
      classList: { add() {} },
      removeAttribute() {},
      closest: () => ({ querySelector: () => button })
    };
  }
  const normal = fittingPre(false);
  const truncated = fittingPre(true);
  app.LIST = { querySelectorAll: () => [normal, truncated] };
  app.releaseFittingPreviews();
  assert.equal(normal.button.removed, 1);
  assert.equal(truncated.button.removed, 0);
});

test('预览弹窗提供固定 ID 的文本分页控件', () => {
  const html = readFileSync(new URL('./pages/history-overlay.html', import.meta.url), 'utf8');
  for (const id of ['modalTextPager', 'modalTextPrev', 'modalTextNext', 'modalTextPage']) {
    assert.match(html, new RegExp('id="' + id + '"'));
  }
  assert.ok(html.indexOf('id="modalTextPrev"') < html.indexOf('id="modalTextPage"'));
  assert.ok(html.indexOf('id="modalTextPage"') < html.indexOf('id="modalTextNext"'));
});
