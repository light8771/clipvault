package clipvault

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"clipboard_ext/internal/clipvault/transfer"
)

type directoryBackupBatch struct {
	stagingDir string
	parts      []string
	size       int64
	maxID      int64
}

// 同一快照内按记录边界拆分，只对格式超限重试。任意一片失败时，
// 调用方清理整个暂存批次，备份进度仍停在上一次成功的位置。
func (snapshot *exportSnapshot) stageDirectoryBackup(cfg DirBackupConfig, now time.Time, scope ExportScope, total int) (directoryBackupBatch, error) {
	var batch directoryBackupBatch
	if err := os.MkdirAll(cfg.Dir, 0o755); err != nil {
		return batch, fmt.Errorf("%s: %w", templateT("backup.err_mkdir", nil), err)
	}
	stagingDir, err := os.MkdirTemp(cfg.Dir, "clipvault-backup-"+now.Format("20060102-150405")+"-*.partial")
	if err != nil {
		return batch, fmt.Errorf("%s: %w", templateT("backup.err_mkdir", nil), err)
	}
	batch.stagingDir = stagingDir

	var writeParts func(ExportScope, int) error
	writeParts = func(partScope ExportScope, count int) error {
		path, size, maxID, err := snapshot.writeBackupFileStream(stagingDir, now, cfg.Password, partScope, cfg.MaxPartMiB<<20)
		if err == nil {
			batch.parts = append(batch.parts, path)
			batch.size += size
			batch.maxID = maxID
			return nil
		}
		if !errors.Is(err, transfer.ErrJSONTooLarge) {
			return err
		}

		leftCount := max(1, count/2)
		boundary, boundaryErr := nthIDInScopeAfter(snapshot.ctx, snapshot.tx, scope, partScope.SinceID, leftCount-1)
		if boundaryErr != nil {
			return fmt.Errorf("%s: %w", templateT("backup.err_seek_boundary", nil), boundaryErr)
		}
		if count == 1 {
			return fmt.Errorf("%s: %w", templateT("backup.err_dir_record_too_large", map[string]any{"id": boundary, "limit": cfg.MaxPartMiB}), err)
		}

		left := partScope
		left.MaxID = boundary
		if err := writeParts(left, leftCount); err != nil {
			return err
		}
		right := partScope
		right.SinceID = boundary
		return writeParts(right, count-leftCount)
	}
	err = writeParts(scope, total)
	return batch, err
}

// 完成的分片放在同一目录。发布通过同一个文件系统上的一次重命名完成。
// 小备份仍直接生成单个 .cvexport 文件。
func (batch *directoryBackupBatch) publish(dir string) (string, error) {
	name := strings.TrimSuffix(filepath.Base(batch.stagingDir), ".partial")
	path := filepath.Join(dir, name)
	if len(batch.parts) == 1 {
		path += ".cvexport"
		if err := renameDirectoryBackup(batch.parts[0], path); err != nil {
			return "", err
		}
		return path, nil
	}
	for index, part := range batch.parts {
		numbered := filepath.Join(batch.stagingDir, fmt.Sprintf("part-%06d.cvexport", index+1))
		if err := renameDirectoryBackup(part, numbered); err != nil {
			return "", err
		}
		batch.parts[index] = numbered
	}
	if err := renameDirectoryBackup(batch.stagingDir, path); err != nil {
		return "", err
	}
	batch.stagingDir = ""
	return path, nil
}

func renameDirectoryBackup(oldPath, newPath string) error {
	if err := os.Rename(oldPath, newPath); err != nil {
		return fmt.Errorf("%s: %w", templateT("backup.err_dir_publish", nil), err)
	}
	return nil
}

func (batch *directoryBackupBatch) cleanup() {
	if batch.stagingDir == "" {
		return
	}
	for _, part := range batch.parts {
		_ = os.Remove(part)
	}
	_ = os.Remove(batch.stagingDir)
}
