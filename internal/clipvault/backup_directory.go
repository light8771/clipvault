package clipvault

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"clipboard_ext/internal/clipvault/transfer"
)

// doDirBackup 执行一次目录备份。调用方必须已持有 execMu
// （runDirBackupLocked / RunDirBackup）。trigger 记录触发方式，
// 用于状态展示与历史记录。
func (bs *BackupService) doDirBackup(cfg Config, trigger string, forceFull bool) error {
	if bs.isStopped() {
		return errBackupStopped
	}

	if bs.license != nil && !bs.license.CanUsePaidFeatures() {
		return errBackupLicenseRequired
	}
	db := cfg.Backup.DirBackup
	if msg := validateDirBackupEnabled(db); msg != "" {
		return fmt.Errorf("%s: %s", templateT("backup.incomplete_dir_prefix", nil), msg)
	}
	bs.markDirRunning(trigger)
	fail := func(now time.Time, scope ExportScope, autoFallback bool, file string, err error) error {
		wm, _ := bs.store.GetBackupWatermark(context.Background(), "dir")
		bs.setDirStatus(makeBackupStatus(now, false, scope, autoFallback, wm, err.Error(), file, trigger))
		bs.recordBackupHistory("dir", trigger, scope.Mode, false, err, db.Dir, "cvexport", 0, 0)
		return err
	}
	normalizedScope, err := normalizeExportRange(db.Scope, cfg.Search.TimeZone)
	if err != nil {
		return fail(time.Now(), db.Scope, false, "", err)
	}
	db.Scope = normalizedScope
	scope, autoFallback, err := resolveBackupScope(bs.store, "dir", db.Scope, db.FullFallbackDays, forceFull)
	if err != nil {
		return fail(time.Now(), db.Scope, false, "", err)
	}
	now := time.Now()
	format := "cvexport"
	// 无数据可备份时跳过：增量没有新记录、或全量时库为空，
	// 都不产生空备份文件，水位线保持不动。
	var batch directoryBackupBatch
	defer batch.cleanup()
	total, err := bs.withBackupRows(scope, func(snapshot *exportSnapshot, total int) error {
		var err error
		batch, err = snapshot.stageDirectoryBackup(db, now, scope, total)
		return err
	})
	if err != nil {
		return fail(now, scope, autoFallback, "", err)
	}
	if total == 0 {
		wm, _ := bs.store.GetBackupWatermark(context.Background(), "dir")
		status := makeBackupStatus(now, true, scope, autoFallback, wm, "", "", trigger)
		status.Skipped = true
		bs.setDirStatus(status)
		bs.recordBackupHistory("dir", trigger, "skipped", true, nil, db.Dir, format, 0, 0)
		bs.logger.Info("dir_backup_skipped_empty", map[string]any{"mode": scope.Mode, "trigger": trigger})
		return nil
	}

	fullPath, err := batch.publish(db.Dir)
	if err != nil {
		return fail(now, scope, autoFallback, "", err)
	}
	wm, wmErr := updateBackupWatermark(bs.store, "dir", scope, batch.maxID)
	if wmErr != nil {
		bs.logger.Error("dir_backup_watermark_failed", wmErr, map[string]any{"mode": scope.Mode})
		return fail(now, scope, autoFallback, fullPath, fmt.Errorf("%s: %w", templateT("backup.err_progress_after_file", nil), wmErr))
	}
	bs.setDirStatus(makeBackupStatus(now, true, scope, autoFallback, wm, "", fullPath, trigger))
	bs.recordBackupHistory("dir", trigger, scope.Mode, true, nil, db.Dir, format, len(batch.parts), total)
	bs.logger.Info("dir_backup_ok", map[string]any{"file": fullPath, "size": batch.size, "parts": len(batch.parts), "mode": scope.Mode, "autoFallback": autoFallback, "trigger": trigger})
	return nil
}

// writeBackupFileStream 将加密备份写入目标目录，扩展名固定为 .cvexport。
func (snapshot *exportSnapshot) writeBackupFileStream(dir string, now time.Time, password string, scope ExportScope, maxJSONBytes int) (string, int64, int64, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", 0, 0, fmt.Errorf("%s: %w", templateT("backup.err_mkdir", nil), err)
	}
	file, err := os.CreateTemp(dir, fmt.Sprintf("clipvault-backup-%s-*.cvexport", now.Format("20060102-150405")))
	if err != nil {
		return "", 0, 0, fmt.Errorf("%s: %w", templateT("backup.err_create_file", nil), err)
	}
	path := file.Name()
	success := false
	defer func() {
		if !success {
			_ = file.Close()
			_ = os.Remove(path)
		}
	}()
	maxID, err := snapshot.exportBackupTo(file, password, scope, maxJSONBytes)
	if err != nil {
		return "", 0, 0, err
	}
	if err := file.Sync(); err != nil {
		return "", 0, 0, fmt.Errorf("%s: %w", templateT("backup.err_sync", nil), err)
	}
	info, err := file.Stat()
	if err != nil {
		return "", 0, 0, fmt.Errorf("%s: %w", templateT("backup.err_stat", nil), err)
	}
	if err := file.Close(); err != nil {
		return "", 0, 0, fmt.Errorf("%s: %w", templateT("backup.err_close", nil), err)
	}
	success = true
	return path, info.Size(), maxID, nil
}

// exportBackupTo 把一份备份写入 dst，永远使用 .cvexport 加密容器：
// 直接加密 JSON 导出，不添加 ZIP 包装。
//
// 目录备份与邮件备份共用此实现，加密密码规则一致。
// 返回最后一条记录的 id（无数据时为 0），供写水印使用。
func (snapshot *exportSnapshot) exportBackupTo(dst io.Writer, password string, scope ExportScope, maxJSONBytes int) (int64, error) {
	if password == "" {
		return 0, errors.New(templateT("backup.err_password_required", nil))
	}
	var maxID int64
	err := WriteCVExport(dst, password, func(plain io.Writer) error {
		var streamErr error
		maxID, streamErr = snapshot.writeJSON(scope, plain, maxJSONBytes)
		return streamErr
	})
	if err != nil {
		if errors.Is(err, transfer.ErrJSONTooLarge) {
			return 0, err
		}
		return 0, fmt.Errorf("%s: %w", templateT("backup.err_write_cvexport", nil), err)
	}
	return maxID, nil
}
