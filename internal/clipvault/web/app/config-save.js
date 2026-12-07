import { app } from "./app-context.js";
import { trapModalFocus } from './modal-controller.js';

const t = window.clipvaultI18n.t;

export function registerConfigSave() {
  app.RESTART_OVERLAY = document.getElementById('restartOverlay');
  app.RESTART_CONFIRM = document.getElementById('restartConfirm');
  app.RESTART_CANCEL = document.getElementById('restartCancelBtn');
  app.RESTART_CONFIRM_BTN = document.getElementById('restartConfirmBtn');
  app.saveTimer = 0;
  app.saveInFlight = false;
  app.activeConfigSave = null;
  app.pendingConfigRevision = 0;
  app.savedConfigRevision = 0;
  app.storageRelocationInFlight = false;
  app.storageRelocationScheduled = false;
  app.storageStatusRequestSequence = 0;
  app.logDirectoryChangeInFlight = false;
  app.diagnosticsExportInFlight = false;
  app.autoSaveBound = false;
  app.hasPendingConfigSave = function hasPendingConfigSave() {
    return app.pendingConfigRevision !== app.savedConfigRevision || app.saveInFlight;
  };
  app.collectConfig = function collectConfig() {
    if (!app.currentCfg) return null;
    const cur = app.currentCfg;
    const has = id => !!document.getElementById(id);
    // 敏感过滤规则只在安全页收集；其他设置页保留服务端当前值，避免清空规则。
    let sensitive = cur.sensitive;
    if (has('filterAuthGate') || has('patternList')) {
      // 当过滤规则被遮蔽（auth gate 可见）时，保留原配置中的 patterns，避免用空数组覆盖
      const gate = document.getElementById('filterAuthGate');
      const patternsMasked = gate && !gate.classList.contains('hidden');
      sensitive = { customPatterns: patternsMasked ? cur.sensitive && cur.sensitive.customPatterns || [] : app.getPatterns() };
    }
    // 通知配置只在外观与通知页收集；其他页面保留当前值，避免清空文案。
    let notifications = cur.notifications;
    if (has('cfg-pauseResumeNotifications')) {
      notifications = {
        ...cur.notifications,
        pauseResume: !!document.getElementById('cfg-pauseResumeNotifications').checked,
        pauseTitle: document.getElementById('cfg-pauseNotificationTitle')?.value.trim() || '',
        pauseBody: document.getElementById('cfg-pauseNotificationBody')?.value.trim() || '',
        resumeTitle: document.getElementById('cfg-resumeNotificationTitle')?.value.trim() || '',
        resumeBody: document.getElementById('cfg-resumeNotificationBody')?.value.trim() || ''
      };
    }
    // 快捷键、图片捕获与弹窗配置只在录制与快捷键页收集与校验；其他页面保留当前值。
    let selectionHotkeys = cur.selectionHotkeys;
    let hotkey = cur.hotkey, searchHotkey = cur.searchHotkey, image = cur.image, popup = cur.popup;
    if (has('cfg-hotkeyEnabled')) {
      const hkEnabled = document.getElementById('cfg-hotkeyEnabled').checked;
      let hkMods = 0;
      document.querySelectorAll('#hotkeyMods .mod-btn input').forEach(cb => {
        if (cb.checked) hkMods |= parseInt(cb.value);
      });
      const hkKeyChar = app.parseVkInput(document.getElementById('cfg-hotkeyKey')?.value);
      if (hkKeyChar === null) {
        app.toast(t('config.hotkey_key_invalid'), 'err');
        return null;
      }
      if (hkEnabled && (hkMods === 0 || hkKeyChar === 0)) {
        app.toast(t('config.hotkey_need_mods'), 'err');
        return null;
      }
      const shkEnabled = document.getElementById('cfg-searchHotkeyEnabled')?.checked || false;
      let shkMods = 0;
      document.querySelectorAll('#searchHotkeyMods .mod-btn input').forEach(cb => {
        if (cb.checked) shkMods |= parseInt(cb.value);
      });
      const shkKeyChar = app.parseVkInput(document.getElementById('cfg-searchHotkeyKey')?.value);
      if (shkKeyChar === null) {
        app.toast(t('config.search_hotkey_key_invalid'), 'err');
        return null;
      }
      if (shkEnabled && (shkMods === 0 || shkKeyChar === 0)) {
        app.toast(t('config.search_hotkey_need_mods'), 'err');
        return null;
      }
      // 防止两个快捷键完全相同
      if (hkEnabled && shkEnabled && hkMods === shkMods && hkKeyChar === shkKeyChar) {
        app.toast(t('config.hotkey_conflict'), 'err');
        return null;
      }
      selectionHotkeys = app.collectSelectionHotkeys([{ enabled: hkEnabled, modifiers: hkMods, key: hkKeyChar }, { enabled: shkEnabled, modifiers: shkMods, key: shkKeyChar }]);
      if (selectionHotkeys === null) return null;
      // 弹窗三动作快捷键：仅 [Ctrl+][Shift+][Alt+]Enter，三者互不相同
      const popupKeyPattern = /^(?:(ctrl|shift|alt)\+){0,3}enter$/i;
      const popupKeys = ['cfg-popupKeyOpen', 'cfg-popupKeyRestore', 'cfg-popupKeyPaste'].map(id => (document.getElementById(id)?.value || '').trim());
      const popupKeyNormalized = popupKeys.map(k => k.toLowerCase());
      if (popupKeyNormalized.some(k => !popupKeyPattern.test(k))) {
        app.toast(t('config.popup_key_invalid'), 'err');
        return null;
      }
      if (new Set(popupKeyNormalized).size !== popupKeyNormalized.length) {
        app.toast(t('config.popup_key_conflict'), 'err');
        return null;
      }
      const imageMaxMB = parseInt(document.getElementById('cfg-imageMaxMB')?.value) || 32;
      hotkey = { enabled: hkEnabled, modifiers: hkMods, key: hkKeyChar };
      searchHotkey = { enabled: shkEnabled, modifiers: shkMods, key: shkKeyChar };
      image = {
        enabled: !!document.getElementById('cfg-imageEnabled')?.checked,
        maxBytes: imageMaxMB * 1024 * 1024
      };
      popup = {
        hideConsecutiveDuplicates: !!document.getElementById('cfg-popupHideConsecutiveDuplicates')?.checked,
        keyOpen: popupKeys[0] || 'Enter',
        keyRestore: popupKeys[1] || 'Shift+Enter',
        keyPaste: popupKeys[2] || 'Ctrl+Enter'
      };
    }
    // 定时备份配置只在备份设置页收集；其他页面保留当前值。
    let backup = cur.backup;
    if (has('cfg-dirBackupEnabled') || has('cfg-emailBackupEnabled')) {
      backup = {
        ...cur.backup,
        dirBackup: {
          ...cur.backup?.dirBackup,
          enabled: document.getElementById('cfg-dirBackupEnabled')?.checked || false,
          runOnStartup: document.getElementById('cfg-dirBackupRunOnStartup')?.checked || false,
          interval: parseInt(document.getElementById('cfg-dirBackupInterval')?.value) || 24,
          maxPartMiB: document.getElementById('cfg-dirBackupMaxPartMiB').valueAsNumber,
          dir: document.getElementById('cfg-dirBackupDir')?.value.trim() || '',
          password: app.backupPwdValue('cfg-dirBackupPwd', 'cfg-dirBackupPwdClear'),
          scope: {
            mode: document.getElementById('cfg-dirBackupScope')?.value || 'full',
            from: '',
            to: ''
          },
          fullFallbackDays: (v => isNaN(v) ? 7 : v)(parseInt(document.getElementById('cfg-dirBackupFullFallbackDays')?.value))
        },
        emailBackup: {
          ...cur.backup?.emailBackup,
          enabled: document.getElementById('cfg-emailBackupEnabled')?.checked || false,
          runOnStartup: document.getElementById('cfg-emailBackupRunOnStartup')?.checked || false,
          interval: parseInt(document.getElementById('cfg-emailBackupInterval')?.value) || 24,
          smtpHost: document.getElementById('cfg-emailBackupSMTPHost')?.value.trim() || '',
          smtpPort: parseInt(document.getElementById('cfg-emailBackupSMTPPort')?.value) || 587,
          smtpUser: document.getElementById('cfg-emailBackupSMTPUser')?.value.trim() || '',
          smtpPass: app.smtpPasswordValue(),
          from: document.getElementById('cfg-emailBackupFrom')?.value.trim() || '',
          to: document.getElementById('cfg-emailBackupTo')?.value.trim() || '',
          password: app.backupPwdValue('cfg-emailBackupPwd', 'cfg-emailBackupPwdClear'),
          subject: document.getElementById('cfg-emailBackupSubject')?.value || '',
          body: document.getElementById('cfg-emailBackupBody')?.value || '',
          style: document.getElementById('cfg-emailBackupStyle')?.value || '',
          accentColor: document.getElementById('cfg-emailBackupAccentColor')?.value || '',
          scope: {
            mode: document.getElementById('cfg-emailBackupScope')?.value || 'full',
            from: '',
            to: ''
          },
          maxPartSize: Number(document.getElementById('cfg-emailBackupMaxPartSize')?.value) * 1024 * 1024,
          fullFallbackDays: (v => isNaN(v) ? 7 : v)(parseInt(document.getElementById('cfg-emailBackupFullFallbackDays')?.value))
        }
      };
    }
    return {
      ...cur,
      brand: {
        ...cur.brand,
        title: document.getElementById('cfg-brandTitle')?.value.trim() || cur.brand?.title || 'ClipVault'
      },
      background: app.backgroundFromForm(),
      appearance: app.appearanceFromForm(),
      navigation: app.navigationFromForm(),
      historyPage: app.historyPageFromForm(),
      maxTextChars: has('cfg-maxTextChars') ? parseInt(document.getElementById('cfg-maxTextChars').value) || 0 : cur.maxTextChars,
      maxFileDropPaths: has('cfg-maxFileDropPaths') ? parseInt(document.getElementById('cfg-maxFileDropPaths').value) || 0 : cur.maxFileDropPaths,
      recordSourceInfo: has('cfg-recordSourceInfo') ? !!document.getElementById('cfg-recordSourceInfo').checked : cur.recordSourceInfo,
      source: has('cfg-sourceShowExe') ? {
        // 展开 currentCfg.source：未来新增字段在前端未渲染时也能保留，不会被覆盖成 undefined
        ...cur.source,
        showExe: !!document.getElementById('cfg-sourceShowExe').checked,
        exeAliases: app.sourceAliases,
        exeWhitelist: app.sourceWhitelist
      } : cur.source,
      sensitive,
      search: has('cfg-listenAddr') ? {
        ...cur.search,
        listenAddr: document.getElementById('cfg-listenAddr').value.trim() || '127.0.0.1:15678',
        timeZone: document.getElementById('cfg-timeZone')?.value.trim() || 'system'
      } : cur.search,
      security: has('cfg-lockSessionTimeout') ? {
        ...cur.security,
        lockSessionTimeout: parseInt(document.getElementById('cfg-lockSessionTimeout').value) || 0,
        secondaryAuthTimeout: parseInt(document.getElementById('cfg-secondaryAuthTimeout')?.value) || 0
      } : cur.security,
      hotkey,
      searchHotkey,
      selectionHotkeys,
      image,
      popup,
      notifications,
      backup
    };
  };
  app.scheduleConfigSave = function scheduleConfigSave(delay) {
    app.pendingConfigRevision++;
    clearTimeout(app.saveTimer);
    if (delay <= 0) {
      app.saveTimer = 0;
      void app.saveConfig();
      return;
    }
    app.saveTimer = setTimeout(() => {
      app.saveTimer = 0;
      void app.saveConfig();
    }, delay);
  };
  app.flushPendingConfigSave = async function flushPendingConfigSave() {
    clearTimeout(app.saveTimer);
    app.saveTimer = 0;
    while (app.hasPendingConfigSave()) {
      if (!(await app.saveConfig())) return false;
    }
    return true;
  };
  app.saveConfig = async function saveConfig() {
    if (app.activeConfigSave) return app.activeConfigSave;
    app.saveInFlight = true;
    app.activeConfigSave = (async () => {
      for (;;) {
        const revision = app.pendingConfigRevision;
        if (!(await app.saveConfigNow())) return false;
        if (revision === app.pendingConfigRevision) {
          app.savedConfigRevision = revision;
          return true;
        }
        clearTimeout(app.saveTimer);
        app.saveTimer = 0;
      }
    })();
    try {
      return await app.activeConfigSave;
    } finally {
      app.activeConfigSave = null;
      app.saveInFlight = false;
    }
  };
  app.saveConfigNow = async function saveConfigNow() {
    const newCfg = app.collectConfig();
    if (!newCfg) return false;
    // 备份相关校验只在备份设置页执行：校验函数读取备份页专有 DOM，
    // 其他页面保存时服务端已存的备份配置由后端自行校验。
    const onBackupPage = !!document.getElementById('cfg-dirBackupEnabled');
    if (onBackupPage) {
      const dirMaxPartMiB = document.getElementById('cfg-dirBackupMaxPartMiB');
      if (!dirMaxPartMiB.validity.valid) {
        app.toast(t('backup.dir_part_size_invalid', { max: dirMaxPartMiB.max }), 'err');
        return false;
      }
      const emailMaxPartSizeMB = newCfg.backup.emailBackup.maxPartSize / (1024 * 1024);
      if (!Number.isInteger(emailMaxPartSizeMB) || emailMaxPartSizeMB < 1 || emailMaxPartSizeMB > 50) {
        app.toast(t('backup.max_part_size_invalid'), 'err');
        return false;
      }
    }

    // 敏感规则以服务端 Go RE2 为唯一语法标准。不要在浏览器中用
    // JavaScript RegExp 预校验；两种引擎的语法不同（例如 Go 支持 (?i)）。

    // 启用定时备份时，先在前端校验配置完整性，避免发送必然失败请求造成"切格式不生效"的错觉。
    if (onBackupPage && newCfg.backup?.dirBackup?.enabled) {
      const missing = app.validateDirBackupConfig();
      if (missing.length) {
        app.toast(t('backup.incomplete_dir', { items: missing.join('、') }), 'err');
        return false;
      }
    }
    if (onBackupPage && newCfg.backup?.emailBackup?.enabled) {
      const missing = app.validateEmailBackupConfig();
      if (missing.length) {
        app.toast(t('backup.incomplete_email', { items: missing.join('、') }), 'err');
        return false;
      }
    }
    const previousSearch = app.currentCfg.search || {};
    const addrChanged = previousSearch.listenAddr !== newCfg.search.listenAddr;
    const openingLAN = addrChanged && app.isLoopbackListenAddress(previousSearch.listenAddr) && !app.isLoopbackListenAddress(newCfg.search.listenAddr);
    if (openingLAN) {
      if (!app.authState.hasLockPassword) {
        app.toast(t('config.lan_needs_lock_password'), 'err');
        return false;
      }
      if (!window.confirm(t('config.lan_confirm'))) {
        document.getElementById('cfg-listenAddr').value = previousSearch.listenAddr;
        app.updateListenAddressWarning();
        app.toast(t('config.lan_cancelled'));
        return false;
      }
    }
    try {
      const res = await app.protectedFetch('/api/v1/config', {
        method: 'PUT',
        headers: {
          'Content-Type': 'application/json',
          'X-ClipVault-Config-Version': app.configVersion || ''
        },
        body: JSON.stringify(newCfg)
      });
      await app.requireOK(res, t('config.save_failed'));
      const d = await res.json();
      app.replaceCurrentConfig(d.config, res.headers.get('X-ClipVault-Config-Version'));
      const runtimeWarning = d.runtimeError || d.hotkeyError;
      if (runtimeWarning) {
        app.toast(t('config.saved_with_warning', { warning: runtimeWarning }), 'err');
      } else {
        app.toast(t('config.saved'));
      }
      if (addrChanged) {
        app.showRestartConfirm();
      }
      return true;
    } catch (e) {
      app.toast(t('config.save_failed_with', { message: e.message || e }), 'err');
      return false;
    }
  };
  app.showRestartConfirm = function showRestartConfirm() {
    app.restartConfirmTrigger = document.activeElement;
    app.RESTART_CONFIRM.classList.remove('hidden');
    requestAnimationFrame(() => app.RESTART_CANCEL.focus());
  };
  app.hideRestartConfirm = function hideRestartConfirm() {
    app.RESTART_CONFIRM.classList.add('hidden');
    if (app.restartConfirmTrigger?.isConnected && typeof app.restartConfirmTrigger.focus === 'function') app.restartConfirmTrigger.focus();
    app.restartConfirmTrigger = null;
  };
  app.RESTART_CONFIRM.addEventListener('keydown', event => {
    if (event.key === 'Escape') {
      event.preventDefault();
      app.hideRestartConfirm();
      return;
    }
    trapModalFocus(app.RESTART_CONFIRM, event);
  });
  app.RESTART_CANCEL.addEventListener('click', () => {
    app.hideRestartConfirm();
    app.toast(t('config.restart_deferred'));
  });
  app.RESTART_CONFIRM_BTN.addEventListener('click', async () => {
    app.hideRestartConfirm();
    await app.doRestart();
  });
  app.doRestart = async function doRestart() {
    app.RESTART_OVERLAY.classList.remove('hidden');
    try {
      const res = await app.fetch('/api/v1/system/restart', {
        method: 'POST'
      });
      if (!res.ok) {
        app.RESTART_OVERLAY.classList.add('hidden');
        app.toast(t('config.restart_request_failed'), 'err');
        return;
      }
    } catch (_) {
      // 服务已开始关闭，fetch 可能失败，继续轮询
    }
    // 开始轮询等待服务恢复
    app.pollRestart();
  };
  app.pollRestart = function pollRestart() {
    let attempts = 0;
    const maxAttempts = 15;
    const interval = setInterval(async () => {
      attempts++;
      if (attempts > maxAttempts) {
        clearInterval(interval);
        app.RESTART_OVERLAY.classList.add('hidden');
        app.toast(t('config.restart_timeout'), 'err');
        return;
      }
      try {
        const res = await app.fetch('/api/v1/session');
        if (res.ok) {
          clearInterval(interval);
          // 新页面已由后端 shellExecute 在新标签页打开，仅隐藏遮罩
          app.RESTART_OVERLAY.classList.add('hidden');
        }
      } catch (_) {
        // 服务尚未恢复，继续轮询
      }
    }, 1000);
  };
}
