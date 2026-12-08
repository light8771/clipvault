import { app } from "./app-context.js";

const t = window.clipvaultI18n.t;

export const TEXT_PREVIEW_MAX_UNITS = 4096;

function highSurrogate(code) {
  return code >= 0xD800 && code <= 0xDBFF;
}

function lowSurrogate(code) {
  return code >= 0xDC00 && code <= 0xDFFF;
}

function splitsSurrogatePair(text, end) {
  return end > 0 && end < text.length && highSurrogate(text.charCodeAt(end - 1)) && lowSurrogate(text.charCodeAt(end));
}

export function truncateUTF16(value, maxUnits) {
  const text = String(value ?? '');
  if (text.length <= maxUnits) return { text, truncated: false };
  let end = maxUnits;
  if (splitsSurrogatePair(text, end)) end--;
  return { text: text.slice(0, end), truncated: true };
}

export function utf16PageBounds(value, maxUnits) {
  const text = String(value ?? '');
  if (!text.length) return [0, 0];
  const bounds = [0];
  let start = 0;
  while (start < text.length) {
    let end = Math.min(start + maxUnits, text.length);
    if (end - start > 1 && splitsSurrogatePair(text, end)) end--;
    if (end === start) end = Math.min(start + maxUnits, text.length);
    bounds.push(end);
    start = end;
  }
  return bounds;
}

export function registerTextUtils() {
  app.esc = function esc(v) {
    return String(v).replace(/[&<>"']/g, c => ({
      '&': '&amp;',
      '<': '&lt;',
      '>': '&gt;',
      '"': '&quot;',
      "'": '&#39;'
    })[c]);
  };
  app.highlight = function highlight(text, q) {
    const e = app.esc(text);
    if (!q.trim()) return e;
    const p = app.esc(q).replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
    try {
      return e.replace(new RegExp(p, 'gi'), m => '<mark>' + m + '</mark>');
    } catch (_) {
      return e;
    }
  };
  // 文本预览按「文本预览行数」配置裁剪（app.previewLines 由 applyHistoryPageLayout
  // 写入，0 为不限制；默认 3 与后端 HistoryPageSettings.PreviewLines 一致）。
  // 裁剪模式下先一律按可溢出渲染，渲染后由 releaseFittingPreviews 实测放开未溢出的卡片。
  // 固定占位由外层 card-body 统一负责，
  // open 只去掉渐隐与「查看」按钮，不改变预览区高度。
  app.textPreviewBody = function textPreviewBody(it, q) {
    const clipped = truncateUTF16(it.text, TEXT_PREVIEW_MAX_UNITS);
    const text = clipped.text;
    const truncation = clipped.truncated ? '\n' + app.esc(t('history.text_preview_truncated')) : '';
    const body = app.highlight(text, q) + truncation;
    const previewLines = Number.isFinite(app.previewLines) ? app.previewLines : 3;
    if (previewLines > 0) {
      const truncated = clipped.truncated ? ' data-truncated="1"' : '';
      return { html: `<pre data-clamp="1"${truncated}>${body}</pre>`, showView: true };
    }
    const long = clipped.truncated || text.length > 500;
    const truncated = clipped.truncated ? ' data-truncated="1"' : '';
    return { html: `<pre${long ? '' : ' class="open"'}${truncated}>${body}</pre>`, showView: long };
  };
  // 渲染后实测：未溢出的文本预览去掉裁剪渐隐，并移除多余的「查看」按钮。
  app.releaseFittingPreviews = function releaseFittingPreviews() {
    app.LIST.querySelectorAll('pre[data-clamp="1"]').forEach(pre => {
      if (pre.scrollHeight > pre.clientHeight + 2) return;
      pre.classList.add('open');
      pre.removeAttribute('data-clamp');
      const btn = pre.closest('article')?.querySelector('[data-action="view-item"]');
      if (btn && pre.dataset?.truncated !== '1') btn.remove();
    });
  };
}
