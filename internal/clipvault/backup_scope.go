package clipvault

import (
	"context"
	"fmt"
	"time"

	backuppolicy "clipboard_ext/internal/clipvault/backup"
)

// 统计、确定分片边界和读取内容使用同一份快照。空范围跳过文件创建。
func (bs *BackupService) withBackupRows(scope ExportScope, export func(*exportSnapshot, int) error) (int, error) {
	var total int
	err := bs.store.withBackupSnapshot(func(snapshot *exportSnapshot) error {
		var err error
		total, err = countInScope(snapshot.ctx, snapshot.tx, scope)
		if err != nil {
			return fmt.Errorf("%s: %w", templateT("backup.err_stats", nil), err)
		}
		if total == 0 {
			return nil
		}
		return export(snapshot, total)
	})
	return total, err
}

// resolveBackupScope 决定本次备份实际执行的范围：incremental 模式读取水位线
// 填 SinceID；无水位线（首次）或距上次全量已满 fullFallbackDays 时转全量兜底。
// forceFull（手动触发）总是执行全量。返回 (scope, autoFallback)，autoFallback
// 仅在自动转全量时为 true（手动 forceFull 不算）。
func resolveBackupScope(store *Store, kind string, configured ExportScope, fullFallbackDays int, forceFull bool) (ExportScope, bool, error) {

	revision, err := store.ocrRevision(context.Background())
	if err != nil {
		return configured, false, err
	}
	tagRevision, err := store.tagRevision(context.Background())
	if err != nil {
		return configured, false, err
	}
	finish := func(scope ExportScope, fallback bool, err error) (ExportScope, bool, error) {
		scope.OCRRevision = revision
		scope.TagRevision = tagRevision
		return scope, fallback, err
	}
	if configured.Mode != "incremental" || forceFull {
		return finish(backuppolicy.ResolveScope(configured, backuppolicy.Watermark{}, fullFallbackDays, time.Now(), forceFull))
	}
	wm, err := store.GetBackupWatermark(context.Background(), kind)
	if err != nil {
		return configured, false, err
	}
	// 旧记录的 OCR 或标签修订不在按 ID 的增量范围内，下次自动转全量。
	// 只确认开始备份前的版本，并发修订会在下次再次触发全量。
	if wm.OCRRevision != revision || wm.TagRevision != tagRevision {
		return finish(ExportScope{Mode: "full"}, true, nil)
	}
	lastFullAt, _ := time.Parse(time.RFC3339, wm.LastFullAt)
	return finish(backuppolicy.ResolveScope(configured, backuppolicy.Watermark{LastItemID: wm.LastItemID, LastFullAt: lastFullAt}, fullFallbackDays, time.Now(), false))

}

// updateBackupWatermark 用实际导出的最大记录 id（exportedMaxID）推进水位线，
// 而不是重新查询——重新查询会与并发剪贴板写入竞态，把从未导出的记录
// 跳过，导致后续所有增量备份永久丢失它们。exportedMaxID<=0 表示没有导出
// 任何数据，水位线保持不动（返回现有值，避免界面状态闪动）。
// range 模式不参与水位线（一次性导出，不影响增量进度）。
// 邮件分片备份逐片调用本函数（scope 视为 incremental）：中途失败时已发出的
// 片段不回滚，下次备份从失败点续发，已发片段不会重复投递。
func updateBackupWatermark(store *Store, kind string, scope ExportScope, exportedMaxID int64) (BackupWatermark, error) {
	wm, err := store.GetBackupWatermark(context.Background(), kind)
	if err != nil {
		return BackupWatermark{}, fmt.Errorf("%s: %w", templateT("backup.err_read_watermark", nil), err)
	}

	if scope.Mode == "range" || exportedMaxID <= 0 {
		return wm, nil
	}
	now := time.Now().UTC().Format(time.RFC3339)
	newWM := BackupWatermark{OCRRevision: scope.OCRRevision, TagRevision: scope.TagRevision, LastItemID: exportedMaxID, LastSentAt: now, LastFullAt: wm.LastFullAt}
	if scope.Mode != "incremental" {
		newWM.LastFullAt = now
	}
	if err := store.SetBackupWatermark(context.Background(), kind, newWM); err != nil {
		return wm, fmt.Errorf("%s: %w", templateT("backup.err_write_watermark", nil), err)
	}
	return newWM, nil
}

// makeBackupStatus 构造一次备份执行的状态快照。
// wm 由调用方提供（成功时取 updateBackupWatermark 的返回值，失败时取一次
// 当前读数），避免这里再查一次 settings。
func makeBackupStatus(now time.Time, ok bool, scope ExportScope, autoFallback bool, wm BackupWatermark, errMsg, file, trigger string) BackupStatus {
	return BackupStatus{
		LastTime:     now,
		LastOK:       ok,
		LastError:    errMsg,
		BackupFile:   file,
		ActualMode:   scope.Mode,
		AutoFallback: autoFallback,
		LastFullAt:   wm.LastFullAt,
		Trigger:      trigger,
	}
}
