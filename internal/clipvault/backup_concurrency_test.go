package clipvault

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"clipboard_ext/internal/clipvault/transfer"
)

func TestEncryptedBackupAllowsForegroundReadsAndRecording(t *testing.T) {
	sourceDir := t.TempDir()
	source, err := OpenStore(StoreOptions{DataDir: sourceDir})
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()

	// 不可压缩的虚构正文使加密器在遍历记录时输出数据块。此时后面的图片还未导出。
	payload := make([]byte, 256<<10)
	if _, err := rand.Read(payload); err != nil {
		t.Fatal(err)
	}
	original := ClipboardItem{
		RecordType: RecordTypeContent, Kind: "text", Format: "CF_UNICODETEXT",
		Text: base64.StdEncoding.EncodeToString(payload), SourceExeName: "fixture.exe",
	}
	if err := source.Save(t.Context(), original); err != nil {
		t.Fatal(err)
	}
	imageItem, pngBytes, _ := saveManagedImageForTransferTest(t, source, sourceDir)
	server := &SearchServer{store: source, cfgMgr: &ConfigManager{cfg: DefaultConfig()}, auth: NewAuthManager()}
	ts := httptest.NewServer(ensureAPIErrorContract(server.envelopeJSON(server.requireAuth(server.handleSourceExes))))
	defer ts.Close()

	reader, writer := io.Pipe()
	var maxID int64
	done := make(chan struct{})
	const password = "fixture-password"
	go func() {
		defer close(done)
		scope := ExportScope{Mode: "full"}
		backup := &BackupService{store: source}
		_, exportErr := backup.withBackupRows(scope, func(snapshot *exportSnapshot, _ int) error {
			var err error
			maxID, err = snapshot.exportBackupTo(writer, password, scope, transfer.MaxJSONBytes)
			return err
		})
		_ = writer.CloseWithError(exportErr)
	}()
	defer func() {
		_ = reader.Close()
		<-done
	}()
	var encrypted bytes.Buffer
	// 读过容器头，暂停消费第一个数据块；直至恢复读取，备份都无法完成。
	if _, err := io.CopyN(&encrypted, reader, 4096); err != nil {
		t.Fatalf("等候备份首个数据块：%v", err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/v1/items/sources?record_type=content", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("备份期间读取来源统计：%v", err)
	}
	defer res.Body.Close()
	var response struct{ Data []ExeStat }
	if err := json.NewDecoder(res.Body).Decode(&response); err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK || len(response.Data) != 1 || response.Data[0] != (ExeStat{Name: "fixture.exe", Count: 1}) {
		t.Fatalf("备份期间来源统计 = %d %+v", res.StatusCode, response.Data)
	}
	newItem := ClipboardItem{RecordType: RecordTypeContent, Kind: "text", Format: "CF_UNICODETEXT", Text: "备份中的虚构记录"}
	if err := source.Save(ctx, newItem); err != nil {
		t.Fatalf("备份期间录制落库：%v", err)
	}
	items, total, err := source.Search(ctx, SearchOptions{Query: newItem.Text, Limit: 10})
	if err != nil || total != 1 || len(items) != 1 || items[0].Text != newItem.Text {
		t.Fatalf("备份期间搜索新增记录：总数 %d，返回 %d，错误 %v", total, len(items), err)
	}

	if _, err := io.Copy(&encrypted, reader); err != nil {
		t.Fatalf("完成备份：%v", err)
	}
	<-done
	if maxID != imageItem.ID {
		t.Fatalf("快照水印 = %d，期望 %d", maxID, imageItem.ID)
	}
	plain, err := DecryptExport(encrypted.Bytes(), password)
	if err != nil {
		t.Fatal(err)
	}
	targetDir := t.TempDir()
	target, err := OpenStore(StoreOptions{DataDir: targetDir})
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	if err := target.ImportFullJSON(t.Context(), plain); err != nil {
		t.Fatal(err)
	}
	items, total, err = target.Search(t.Context(), SearchOptions{Kind: "text", Limit: 10, IncludeSensitive: true})
	if err != nil || total != 1 || len(items) != 1 || items[0].Text != original.Text {
		t.Fatalf("恢复后的文本快照：总数 %d，返回 %d，错误 %v", total, len(items), err)
	}
	assertImportedManagedImage(t, target, targetDir, pngBytes)
}
