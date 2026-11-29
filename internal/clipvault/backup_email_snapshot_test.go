package clipvault

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"os"
	"testing"
	"time"
)

func TestEmailBackupPartsKeepOriginalRowsAfterConcurrentWrites(t *testing.T) {
	store, err := OpenStore(StoreOptions{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	type expectedRow struct {
		id   int64
		text string
	}
	var originals []expectedRow
	for range 3 {
		// 两条记录的压缩密文超过单封上限，一条可以放入。
		payload := make([]byte, 24<<10)
		if _, err := rand.Read(payload); err != nil {
			t.Fatal(err)
		}
		item := ClipboardItem{
			RecordType: RecordTypeContent, Kind: "text", Format: "CF_UNICODETEXT",
			Text: base64.StdEncoding.EncodeToString(payload),
		}
		id, err := store.saveWithID(t.Context(), item)
		if err != nil {
			t.Fatal(err)
		}
		originals = append(originals, expectedRow{id: id, text: item.Text})
	}
	lastOriginalID := originals[len(originals)-1].id

	cfg := DefaultConfig().Backup.EmailBackup
	cfg.Password = "fixture-password"
	cfg.MaxPartSize = 54 << 10
	scope := ExportScope{Mode: "full"}
	backup := &BackupService{store: store}
	var parts []emailBackupPartFile
	var endID int64
	total, err := backup.withBackupRows(scope, func(snapshot *exportSnapshot, count int) error {
		// 快照已统计行数，但还没有查任何分片的 ID 边界或正文。
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		if err := store.Delete(ctx, lastOriginalID); err != nil {
			return err
		}
		if err := store.Save(ctx, ClipboardItem{
			RecordType: RecordTypeContent, Kind: "text", Format: "CF_UNICODETEXT", Text: "分片快照建立后的新增文本",
		}); err != nil {
			return err
		}
		var err error
		parts, _, endID, err = snapshot.exportEmailPartFilesSized(cfg, scope, count)
		return err
	})
	defer cleanupEmailPartFiles(parts)
	if err != nil {
		t.Fatal(err)
	}
	if len(parts) < 2 || total != len(originals) || endID != lastOriginalID {
		t.Fatalf("生成 %d 个附件，记录总数 %d，最终水印 %d，期望 %d 条、最终 ID %d", len(parts), total, endID, len(originals), lastOriginalID)
	}

	seen := 0
	for i, part := range parts {
		encrypted, err := os.ReadFile(part.path)
		if err != nil {
			t.Fatal(err)
		}
		plain, err := DecryptExport(encrypted, cfg.Password)
		if err != nil {
			t.Fatal(err)
		}
		var data ExportData
		if err := json.Unmarshal(plain, &data); err != nil {
			t.Fatal(err)
		}
		if len(data.Items) == 0 || data.Items[len(data.Items)-1].ID != part.endID {
			t.Fatalf("附件 %d 的末条记录和分片水印 %d 不符", i+1, part.endID)
		}
		for _, item := range data.Items {
			if seen >= len(originals) || item.ID != originals[seen].id || item.Text != originals[seen].text {
				t.Fatalf("附件 %d 的记录 %d 与原快照第 %d 条不符", i+1, item.ID, seen+1)
			}
			seen++
		}
	}
	if seen != total {
		t.Fatalf("解密后共 %d 条，快照统计 %d 条", seen, total)
	}
	t.Logf("解密 %d 个附件，还原原快照 %d 条文本，最终水印 %d", len(parts), seen, endID)
}
