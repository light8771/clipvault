package clipvault

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"clipboard_ext/internal/clipvault/transfer"
)

func TestOversizedJSONCannotBecomeSuccessfulBackup(t *testing.T) {
	store, _ := imageBackupSizeTestStore(t, 49)
	scope := ExportScope{Mode: "full"}
	if maxID, err := store.StreamExport(context.Background(), scope, io.Discard); maxID != 0 || !errors.Is(err, transfer.ErrJSONTooLarge) {
		t.Fatalf("oversized manual export: maxID=%d err=%v", maxID, err)
	}
	backupDir := t.TempDir()
	snapshot := backupSnapshotForTest(t, store)
	defer snapshot.tx.Rollback()
	path, size, maxID, err := snapshot.writeBackupFileStream(backupDir, time.Now(), "SizeBoundaryPass", scope, transfer.MaxJSONBytes)
	if !errors.Is(err, transfer.ErrJSONTooLarge) || path != "" || size != 0 || maxID != 0 {
		t.Fatalf("oversized backup: path=%q size=%d maxID=%d err=%v", path, size, maxID, err)
	}
	files, err := os.ReadDir(backupDir)
	if err != nil || len(files) != 0 {
		t.Fatalf("failed backup left files: %v, %v", files, err)
	}
}

func TestDirectoryBackupSplitsAndRestoresOversizedJSON(t *testing.T) {
	const records = 49
	source, _ := imageBackupSizeTestStore(t, records)
	logger, err := NewDailyLogger(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = logger.Close() })
	service := &BackupService{store: source, logger: logger}
	backupDir := t.TempDir()
	cfg := completeScheduledBackupConfig()
	cfg.Backup.DirBackup.Dir = backupDir
	cfg.Backup.DirBackup.Scope = ExportScope{Mode: "full"}
	if err := service.runDirBackupLocked(cfg, backupTriggerStartup, false); err != nil {
		t.Fatal(err)
	}
	status := service.DirStatus()
	batches, err := os.ReadDir(backupDir)
	if err != nil || len(batches) != 1 || !batches[0].IsDir() || filepath.Join(backupDir, batches[0].Name()) != status.BackupFile || !status.LastOK {
		t.Fatalf("backup directory: %v, status=%+v, err=%v", batches, status, err)
	}
	parts, err := os.ReadDir(status.BackupFile)
	if err != nil || len(parts) != 2 || parts[0].Name() != "part-000001.cvexport" || parts[1].Name() != "part-000002.cvexport" {
		t.Fatalf("backup parts: %v, err=%v", parts, err)
	}
	ctx := context.Background()
	wm, err := source.GetBackupWatermark(ctx, "dir")
	if err != nil || wm.LastItemID != records {
		t.Fatalf("watermark: %+v, err=%v", wm, err)
	}
	history, err := source.ListBackupHistory(ctx, "dir", 1)
	if err != nil || len(history) != 1 || !history[0].OK || history[0].Parts != len(parts) || history[0].Items != records {
		t.Fatalf("backup history: %+v, err=%v", history, err)
	}

	target, err := OpenStore(StoreOptions{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	server := &SearchServer{store: target}
	for index, part := range parts {
		func() {
			encrypted, err := os.Open(filepath.Join(status.BackupFile, part.Name()))
			if err != nil {
				t.Fatal(err)
			}
			defer encrypted.Close()
			plain, err := os.CreateTemp(t.TempDir(), "plain-*")
			if err != nil {
				t.Fatal(err)
			}
			defer plain.Close()
			if err := DecryptCVExport(plain, encrypted, cfg.Backup.DirBackup.Password); err != nil {
				t.Fatal(err)
			}
			if err := server.importDecryptedExport(ctx, plain); err != nil {
				t.Fatal(err)
			}
			want := []int{records / 2, records}[index]
			if count, err := target.CountAll(ctx); err != nil || count != want {
				t.Fatalf("count after part %d: got %d, want %d, err=%v", index+1, count, want, err)
			}
		}()
	}
}

func TestDirectoryBackupUsesConfiguredPartSize(t *testing.T) {
	const records = 3
	source, _ := imageBackupSizeTestStore(t, records)
	logger, err := NewDailyLogger(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = logger.Close() })
	service := &BackupService{store: source, logger: logger}
	cfg := completeScheduledBackupConfig()
	cfg.Backup.DirBackup.Dir = t.TempDir()
	cfg.Backup.DirBackup.Scope = ExportScope{Mode: "full"}
	cfg.Backup.DirBackup.MaxPartMiB = 16
	if err := service.runDirBackupLocked(cfg, backupTriggerStartup, false); err != nil {
		t.Fatal(err)
	}
	parts, err := os.ReadDir(service.DirStatus().BackupFile)
	if err != nil || len(parts) != records {
		t.Fatalf("16 MiB backup: parts=%v, err=%v", parts, err)
	}

	cfg.Backup.DirBackup.Dir = t.TempDir()
	cfg.Backup.DirBackup.MaxPartMiB = 8
	if err := service.runDirBackupLocked(cfg, backupTriggerStartup, false); !errors.Is(err, transfer.ErrJSONTooLarge) {
		t.Fatalf("8 MiB backup: err=%v", err)
	}
	afterFailure, err := os.ReadDir(cfg.Backup.DirBackup.Dir)
	if err != nil || len(afterFailure) != 0 {
		t.Fatalf("failed backup left files: %v, %v", afterFailure, err)
	}
	wm, err := source.GetBackupWatermark(t.Context(), "dir")
	if err != nil || wm.LastItemID != records {
		t.Fatalf("watermark after failure: %+v, err=%v", wm, err)
	}
}

func imageBackupSizeTestStore(t *testing.T, count int) (*Store, string) {
	t.Helper()
	dataDir := t.TempDir()
	store, err := OpenStore(StoreOptions{DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	// A valid PNG plus trailing padding is accepted by the image validator.
	// Repeated references create a highly compressible >500 MiB JSON export
	// while keeping the fixture's database and on-disk image small.
	payload := append(managedImageTestPNG(t), make([]byte, 8<<20)...)
	storedPath := "images/2026/09/size-boundary.png"
	fullPath := filepath.Join(dataDir, filepath.FromSlash(storedPath))
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fullPath, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	hash := hashBytes(payload)
	for i := 0; i < count; i++ {
		if err := store.Save(context.Background(), ClipboardItem{
			RecordType: RecordTypeContent, Kind: "image", Format: "CLIPVAULT_IMAGE_FILE",
			Text: storedPath, ByteLen: len(payload), ContentSHA256: hash, MetaJSON: "{}",
		}); err != nil {
			t.Fatal(err)
		}
	}
	return store, hash
}

func TestEmailBackupSplitsAtFormatSizeLimit(t *testing.T) {
	const recordCount = 51
	source, imageHash := imageBackupSizeTestStore(t, recordCount)
	snapshot := backupSnapshotForTest(t, source)
	defer snapshot.tx.Rollback()
	for _, format := range []string{"cvexport"} {
		t.Run(format, func(t *testing.T) {
			cfg := DefaultConfig().Backup.EmailBackup
			cfg.Password, cfg.MaxPartSize = "SizeBoundaryPass", 20<<20
			parts, ext, maxID, err := snapshot.exportEmailPartFilesSized(cfg, ExportScope{Mode: "full"}, recordCount)
			if err != nil {
				t.Fatal(err)
			}
			defer cleanupEmailPartFiles(parts)
			if len(parts) < 2 || ext != "cvexport" || maxID != recordCount {
				t.Fatalf("split backup: parts=%d ext=%q maxID=%d", len(parts), ext, maxID)
			}
			targetDir := t.TempDir()
			target, err := OpenStore(StoreOptions{DataDir: targetDir})
			if err != nil {
				t.Fatal(err)
			}
			defer target.Close()
			server := &SearchServer{store: target}
			lastID := int64(0)
			for _, part := range parts {
				if part.endID <= lastID || part.endID > maxID {
					t.Fatalf("invalid part boundary: %d after %d", part.endID, lastID)
				}
				size, err := emailBackupFileMessageSize(cfg, ext, time.Unix(0, 0), maxEmailParts-1, maxEmailParts, part.path)
				if err != nil || size > int64(cfg.MaxPartSize) {
					t.Fatalf("part MIME size=%d err=%v", size, err)
				}
				encrypted, err := os.Open(part.path)
				if err != nil {
					t.Fatal(err)
				}
				defer encrypted.Close()
				plain, err := os.CreateTemp(t.TempDir(), "plain-*")
				if err != nil {
					t.Fatal(err)
				}
				defer plain.Close()
				if err := DecryptCVExport(plain, encrypted, cfg.Password); err != nil {
					t.Fatal(err)
				}
				if err := server.importDecryptedExport(context.Background(), plain); err != nil {
					t.Fatal(err)
				}
				count, err := target.CountAll(context.Background())
				if err != nil || int64(count) != part.endID {
					t.Fatalf("restored through ID %d: count=%d err=%v", part.endID, count, err)
				}
				lastID = part.endID
			}
			if lastID != maxID {
				t.Fatalf("last part ends at %d, want %d", lastID, maxID)
			}
			items, total, err := target.Search(context.Background(), SearchOptions{Limit: 100, IncludeSensitive: true})
			if err != nil || total != recordCount || len(items) != recordCount {
				t.Fatalf("restored images: items=%d total=%d err=%v", len(items), total, err)
			}
			for _, item := range items {
				path, err := resolveManagedImagePath(Environment{DataDir: targetDir}, item.Text)
				if err != nil {
					t.Fatal(err)
				}
				data, err := os.ReadFile(path)
				if err != nil || hashBytes(data) != imageHash || item.ContentSHA256 == nil || *item.ContentSHA256 != imageHash {
					t.Fatalf("restored image %d differs: %v", item.ID, err)
				}
			}
		})
	}
}

func TestEmailBackupDoesNotSplitAroundMissingImage(t *testing.T) {
	dataDir := t.TempDir()
	source, err := OpenStore(StoreOptions{DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	if err := source.Save(context.Background(), ClipboardItem{
		RecordType: RecordTypeContent, Kind: "text", Format: "CF_UNICODETEXT",
		Text: "record before missing image", MetaJSON: "{}",
	}); err != nil {
		t.Fatal(err)
	}
	_, _, imagePath := saveManagedImageForTransferTest(t, source, dataDir)
	if err := os.Remove(imagePath); err != nil {
		t.Fatal(err)
	}
	snapshot := backupSnapshotForTest(t, source)
	defer snapshot.tx.Rollback()
	for _, format := range []string{"cvexport"} {
		t.Run(format, func(t *testing.T) {
			cfg := DefaultConfig().Backup.EmailBackup
			cfg.Password, cfg.MaxPartSize = "SizeBoundaryPass", 20<<20
			parts, _, maxID, err := snapshot.exportEmailPartFilesSized(cfg, ExportScope{Mode: "full"}, 2)
			defer cleanupEmailPartFiles(parts)
			if !errors.Is(err, os.ErrNotExist) || len(parts) != 0 || maxID != 0 {
				t.Fatalf("missing image: parts=%d maxID=%d err=%v", len(parts), maxID, err)
			}
		})
	}
}
