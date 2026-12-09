package clipvault

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestItemTagsEditAndSearch(t *testing.T) {
	store := newExportTestStore(t)
	ctx := t.Context()
	attach := func(item, old int64, name string) {
		t.Helper()
		if err := store.changeItemTag(ctx, item, old, name, true); err != nil {
			t.Fatal(err)
		}
	}
	attach(1, 0, "报销 50%_")
	attach(2, 0, "报销 50%_")
	if err := store.changeItemTag(ctx, 2, 0, strings.Repeat("😀", 51), true); !errors.Is(err, errInvalidTag) {
		t.Fatalf("标签长度校验 = %v", err)
	}
	attach(2, 0, strings.Repeat("😀", 50))
	for i := range 11 {
		attach(2, 0, fmt.Sprintf("其他标签%d", i))
	}
	tags, err := store.findTags(ctx, "50%_", true, false, 0, 0)
	if err != nil || len(tags) != 1 {
		t.Fatalf("模糊查找 = %#v, %v", tags, err)
	}
	tagID := tags[0].ID
	attach(1, tagID, "报销 50%_")
	exact, err := store.findTags(ctx, "报销", false, false, 0, 0)
	if err != nil || len(exact) != 0 {
		t.Fatalf("精确查询匹配了部分名称 = %#v, %v", exact, err)
	}
	if _, total, err := store.Search(ctx, SearchOptions{TagID: tagID}); err != nil || total != 2 {
		t.Fatalf("按 ID 筛选总数 = %d, %v", total, err)
	}
	attach(1, tagID, "已报销")
	matched, total, err := store.Search(ctx, SearchOptions{TagID: tagID})
	if err != nil || total != 1 || matched[0].ID != 2 {
		t.Fatalf("改名影响了其他记录 = %#v, %d, %v", matched, total, err)
	}
	item, err := store.GetByID(ctx, 1)
	if err != nil || item.Text != "hello world" {
		t.Fatalf("原文 = %q, %v", item.Text, err)
	}
	if _, total, err := store.Search(ctx, SearchOptions{Query: "已报销"}); err != nil || total != 0 {
		t.Fatalf("正文搜索命中了标签 = %d, %v", total, err)
	}
	attach(2, tagID, "")
	if tags, err := store.findTags(ctx, "50%_", true, false, 0, 0); err != nil || len(tags) != 1 || tags[0].ID != tagID {
		t.Fatalf("最后一条关联移除后的真零标签 = %#v, %v", tags, err)
	}
	if err := store.Delete(ctx, 1); err != nil {
		t.Fatal(err)
	}
	var dangling int
	if err := store.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM item_tags WHERE "+itemTagVarcharKey("item_id")+" = ?", itemTagIDString(1)).Scan(&dangling); err != nil || dangling != 0 {
		t.Fatalf("删除记录后关联数 = %d, %v", dangling, err)
	}
}

func TestItemTagsRespectSecondaryAuth(t *testing.T) {
	store := newExportTestStore(t)
	ctx := t.Context()
	if err := store.SetSensitive(ctx, 1, true); err != nil {
		t.Fatal(err)
	}
	if err := store.changeItemTag(ctx, 1, 0, "私有备注", true); err != nil {
		t.Fatal(err)
	}
	tags, err := store.findTags(ctx, "私有备注", false, true, 0, 0)
	if err != nil || len(tags) != 1 {
		t.Fatalf("已认证候选 = %#v, %v", tags, err)
	}
	server, auth, session := newMaskTestServer(t, store)
	request := func(handler http.HandlerFunc, path string, status int, contains bool) {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.AddCookie(&http.Cookie{Name: sessionCookieName, Value: session})
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status || strings.Contains(w.Body.String(), "私有备注") != contains {
			t.Fatalf("%s = %d %s", path, w.Code, w.Body.String())
		}
	}
	request(server.handleFindTags, "/?name=%E7%A7%81&fuzzy=1", http.StatusOK, false)
	request(server.handleSearch, "/", http.StatusOK, false)
	request(server.handleItemTags, "/?item_id=1", http.StatusForbidden, false)
	if _, total, err := store.Search(ctx, SearchOptions{TagID: tags[0].ID, IncludeSensitivePlaceholders: true}); err != nil || total != 0 {
		t.Fatalf("锁定时标签筛选总数 = %d, %v", total, err)
	}
	auth.GrantSecondaryAuth(session, 1)
	request(server.handleItemTags, "/?item_id=1", http.StatusOK, true)
	request(server.handleSearch, fmt.Sprintf("/?tag_id=%d", tags[0].ID), http.StatusOK, true)
}

func TestManagedTagsRenameAndDeleteAllLinks(t *testing.T) {
	store := newExportTestStore(t)
	ctx := t.Context()
	for _, itemID := range []int64{1, 2} {
		if err := store.changeItemTag(ctx, itemID, 0, "共同标签", true); err != nil {
			t.Fatal(err)
		}
	}
	tags, err := store.listManagedTags(ctx, "标签", true, 0, 0)
	if err != nil || len(tags) != 1 || tags[0].Items != 2 {
		t.Fatalf("标签管理列表 = %#v, %v", tags, err)
	}
	id := tags[0].ID
	renamed := "统一名称"
	if err := store.changeManagedTag(ctx, id, &renamed, true, 1); !errors.Is(err, errTagOutsideWindow) {
		t.Fatalf("变更浏览范围外的标签 = %v", err)
	}
	if err := store.changeManagedTag(ctx, id, &renamed, true, 0); err != nil {
		t.Fatal(err)
	}
	tags, err = store.listManagedTags(ctx, renamed, true, 0, 0)
	if err != nil || len(tags) != 1 || tags[0].ID != id || tags[0].Items != 2 {
		t.Fatalf("全局改名后的标签 = %#v, %v", tags, err)
	}
	if err := store.changeManagedTag(ctx, id, nil, true, 0); err != nil {
		t.Fatal(err)
	}
	if _, total, err := store.Search(ctx, SearchOptions{TagID: id}); err != nil || total != 0 {
		t.Fatalf("删除标签后关联总数 = %d, %v", total, err)
	}
	if _, total, err := store.Search(ctx, SearchOptions{}); err != nil || total != 2 {
		t.Fatalf("删除标签后正文总数 = %d, %v", total, err)
	}
}

func TestManagedTagsOneTimeSecondaryTokenSeesSensitiveLinks(t *testing.T) {
	store := newExportTestStore(t)
	ctx := t.Context()
	if err := store.SetSensitive(ctx, 1, true); err != nil {
		t.Fatal(err)
	}
	for _, itemID := range []int64{1, 2} {
		if err := store.changeItemTag(ctx, itemID, 0, "受保护标签", true); err != nil {
			t.Fatal(err)
		}
	}
	server, auth, session := newMaskTestServer(t, store)
	listHandler := server.requireSecondary(server.handleListManagedTags)

	request := httptest.NewRequest(http.MethodGet, "/api/v1/tags/manage", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookieName, Value: session})
	result := httptest.NewRecorder()
	listHandler(result, request)
	if result.Code != http.StatusForbidden {
		t.Fatalf("无二次授权的管理列表状态 = %d, body=%s", result.Code, result.Body.String())
	}
	if auth.HasSecondaryAuth(session) {
		t.Fatal("无二次授权的请求建立了缓存授权")
	}

	listToken, err := auth.GenerateSecondaryToken(session)
	if err != nil {
		t.Fatal(err)
	}
	request = httptest.NewRequest(http.MethodGet, "/api/v1/tags/manage", nil)
	request.AddCookie(&http.Cookie{Name: sessionCookieName, Value: session})
	request.Header.Set("X-ClipVault-Secondary-Token", listToken)
	result = httptest.NewRecorder()
	listHandler(result, request)
	if result.Code != http.StatusOK {
		t.Fatalf("一次性 token 的管理列表状态 = %d, body=%s", result.Code, result.Body.String())
	}
	if auth.HasSecondaryAuth(session) {
		t.Fatal("一次性 token 建立了缓存授权")
	}
	var listResp struct {
		Tags []struct {
			ID    int64 `json:"id"`
			Items int64 `json:"items"`
		} `json:"tags"`
	}
	if err := json.Unmarshal(result.Body.Bytes(), &listResp); err != nil {
		t.Fatal(err)
	}
	if len(listResp.Tags) != 1 || listResp.Tags[0].Items != 2 {
		t.Fatalf("一次性 token 的管理列表 = %#v", listResp.Tags)
	}

	changeToken, err := auth.GenerateSecondaryToken(session)
	if err != nil {
		t.Fatal(err)
	}
	request = httptest.NewRequest(http.MethodPatch, "/api/v1/tags/manage?id="+strconv.FormatInt(listResp.Tags[0].ID, 10), strings.NewReader(`{"name":"受保护改名"}`))
	request.AddCookie(&http.Cookie{Name: sessionCookieName, Value: session})
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-ClipVault-Secondary-Token", changeToken)
	result = httptest.NewRecorder()
	server.requireSecondary(server.handleChangeManagedTag)(result, request)
	if result.Code != http.StatusOK {
		t.Fatalf("一次性 token 的管理修改状态 = %d, body=%s", result.Code, result.Body.String())
	}
	if auth.HasSecondaryAuth(session) {
		t.Fatal("一次性 token 修改建立了缓存授权")
	}
	renamed, err := store.findTags(ctx, "受保护改名", false, true, 0, 0)
	if err != nil || len(renamed) != 1 || renamed[0].ID != listResp.Tags[0].ID {
		t.Fatalf("一次性 token 修改后的标签 = %#v, %v", renamed, err)
	}
}

func TestManagedTagOneTimeTokenStillRejectsOutsideWindow(t *testing.T) {
	ctx := context.Background()
	store, err := OpenStore(StoreOptions{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	texts := make([]string, 0, FreeTierVisibleLimit+1)
	for i := 0; i < FreeTierVisibleLimit+1; i++ {
		texts = append(texts, "window-"+strconv.Itoa(i))
	}
	saveFreeTierItems(t, store, texts)
	if err := store.changeItemTag(ctx, 1, 0, "窗口保护", true); err != nil {
		t.Fatal(err)
	}
	if err := store.changeItemTag(ctx, int64(FreeTierVisibleLimit+1), 0, "窗口保护", true); err != nil {
		t.Fatal(err)
	}
	tags, err := store.findTags(ctx, "窗口保护", false, true, 0, 0)
	if err != nil || len(tags) != 1 {
		t.Fatalf("窗口保护标签 = %#v, %v", tags, err)
	}
	server, auth, session := newMaskTestServer(t, store)
	server.license = newUnlicensedManager(t)
	token, err := auth.GenerateSecondaryToken(session)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPatch, "/api/v1/tags/manage?id="+strconv.FormatInt(tags[0].ID, 10), strings.NewReader(`{"name":"窗口外改名"}`))
	request.AddCookie(&http.Cookie{Name: sessionCookieName, Value: session})
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-ClipVault-Secondary-Token", token)
	result := httptest.NewRecorder()
	server.requireSecondary(server.handleChangeManagedTag)(result, request)
	if result.Code != http.StatusPaymentRequired {
		t.Fatalf("窗口外管理修改状态 = %d, body=%s", result.Code, result.Body.String())
	}
}

func TestZeroAssociationTagVisibleReusableAndManageable(t *testing.T) {
	store := newExportTestStore(t)
	ctx := t.Context()
	if err := store.changeItemTag(ctx, 1, 0, "零关联", true); err != nil {
		t.Fatal(err)
	}
	candidates, err := store.findTags(ctx, "零关联", false, true, 0, 0)
	if err != nil || len(candidates) != 1 {
		t.Fatalf("初始标签候选 = %#v, %v", candidates, err)
	}
	tagID := candidates[0].ID
	if err := store.changeManagedTag(ctx, tagID+1000, nil, true, 0); !errors.Is(err, ErrItemNotFound) {
		t.Fatalf("不存在标签的管理删除 = %v", err)
	}
	if err := store.changeItemTag(ctx, 1, tagID, "", true); err != nil {
		t.Fatal(err)
	}
	managed, err := store.listManagedTags(ctx, "零关联", true, 0, 0)
	if err != nil || len(managed) != 1 || managed[0].ID != tagID || managed[0].Items != 0 {
		t.Fatalf("真零标签管理列表 = %#v, %v", managed, err)
	}
	zeroCandidates, err := store.findTags(ctx, "零关联", false, true, 0, 0)
	if err != nil || len(zeroCandidates) != 1 || zeroCandidates[0].ID != tagID {
		t.Fatalf("真零标签编辑候选 = %#v, %v", zeroCandidates, err)
	}
	renamed := "复用零关联"
	if err := store.changeManagedTag(ctx, tagID, &renamed, true, 0); err != nil {
		t.Fatalf("重命名真零标签 = %v", err)
	}
	if err := store.changeItemTag(ctx, 2, 0, renamed, true); err != nil {
		t.Fatal(err)
	}
	reused, err := store.findTags(ctx, renamed, false, true, 0, 0)
	if err != nil || len(reused) != 1 || reused[0].ID != tagID {
		t.Fatalf("复用真零标签后的候选 = %#v, %v", reused, err)
	}
	if err := store.changeItemTag(ctx, 2, tagID, "", true); err != nil {
		t.Fatal(err)
	}
	if err := store.changeManagedTag(ctx, tagID, nil, true, 0); err != nil {
		t.Fatalf("删除真零标签 = %v", err)
	}
	if tags, err := store.findTags(ctx, renamed, false, true, 0, 0); err != nil || len(tags) != 0 {
		t.Fatalf("删除真零标签后的候选 = %#v, %v", tags, err)
	}
}

func TestManagedTagWindowCountsVisibleAndHidesInvisible(t *testing.T) {
	store := newExportTestStore(t)
	ctx := t.Context()
	if err := store.SetSensitive(ctx, 1, true); err != nil {
		t.Fatal(err)
	}
	for _, itemID := range []int64{1, 2} {
		if err := store.changeItemTag(ctx, itemID, 0, "共同窗口", true); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.changeItemTag(ctx, 1, 0, "仅旧窗口", true); err != nil {
		t.Fatal(err)
	}
	shared, err := store.findTags(ctx, "共同窗口", false, true, 0, 0)
	if err != nil || len(shared) != 1 {
		t.Fatalf("共享标签候选 = %#v, %v", shared, err)
	}
	oldOnly, err := store.findTags(ctx, "仅旧窗口", false, true, 0, 0)
	if err != nil || len(oldOnly) != 1 {
		t.Fatalf("旧记录标签候选 = %#v, %v", oldOnly, err)
	}
	managed, err := store.listManagedTags(ctx, "窗口", true, 1, 0)
	if err != nil || len(managed) != 1 || managed[0].ID != shared[0].ID || managed[0].Items != 1 {
		t.Fatalf("窗口内标签管理列表 = %#v, %v", managed, err)
	}
	if _, total, err := store.Search(ctx, SearchOptions{TagID: shared[0].ID, IncludeSensitive: true, RestrictToLatestN: 1}); err != nil || int64(total) != managed[0].Items {
		t.Fatalf("标签筛选总数 = %d，管理计数 = %d, %v", total, managed[0].Items, err)
	}
	renamed := "部分可见改名"
	if err := store.changeManagedTag(ctx, shared[0].ID, &renamed, true, 1); !errors.Is(err, errTagOutsideWindow) {
		t.Fatalf("部分可见标签管理修改 = %v", err)
	}
	if tags, err := store.findTags(ctx, "仅旧窗口", false, true, 1, 0); err != nil || len(tags) != 0 {
		t.Fatalf("仅窗口外标签候选 = %#v, %v", tags, err)
	}
	if tags, err := store.findTags(ctx, "仅旧窗口", false, false, 0, 0); err != nil || len(tags) != 0 {
		t.Fatalf("仅权限外标签候选 = %#v, %v", tags, err)
	}
	if tags, err := store.findTags(ctx, "仅旧窗口", false, true, 0, 0); err != nil || len(tags) != 1 || tags[0].ID != oldOnly[0].ID {
		t.Fatalf("授权且全量后的标签候选 = %#v, %v", tags, err)
	}
}

func TestItemTagsRoundTripAndBackupRevision(t *testing.T) {
	ctx := t.Context()
	source := newExportTestStore(t)
	configured := ExportScope{Mode: "incremental"}
	if err := source.SetBackupWatermark(ctx, "dir", BackupWatermark{
		LastItemID: 2, LastFullAt: time.Now().UTC().Format(time.RFC3339),
	}); err != nil {
		t.Fatal(err)
	}
	if err := source.changeItemTag(ctx, 1, 0, "补充说明", true); err != nil {
		t.Fatal(err)
	}
	scope, fallback, err := resolveBackupScope(source, "dir", configured, 30, false)
	if err != nil || scope.TagRevision <= 0 || scope.Mode != "full" || !fallback {
		t.Fatalf("旧记录修改后的备份范围 = %+v, %v, %v", scope, fallback, err)
	}
	var raw bytes.Buffer
	if _, err := source.StreamExport(ctx, ExportScope{Mode: "full"}, &raw); err != nil {
		t.Fatal(err)
	}
	encrypted, err := EncryptExport(raw.Bytes(), "fixture-passphrase")
	if err != nil {
		t.Fatal(err)
	}
	workbook, err := source.ExportXLSX(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{"json", "cvexport", "xlsx"} {
		t.Run(format, func(t *testing.T) {
			target := newExportTestStore(t)
			if err := target.changeItemTag(ctx, 2, 0, "已有标签", true); err != nil {
				t.Fatal(err)
			}
			var err error
			switch format {
			case "json":
				err = target.ImportFullJSONReader(ctx, bytes.NewReader(raw.Bytes()))
			case "cvexport":
				var plain bytes.Buffer
				err = DecryptCVExport(&plain, bytes.NewReader(encrypted), "fixture-passphrase")
				if err == nil {
					err = target.ImportFullJSONReader(ctx, &plain)
				}
			case "xlsx":
				err = target.ImportXLSX(ctx, workbook)
			}
			if err != nil {
				t.Fatal(err)
			}
			tags, err := target.findTags(ctx, "补充说明", false, false, 0, 0)
			if err != nil || len(tags) != 1 || tags[0].ID == 1 {
				t.Fatalf("恢复后的标签 ID = %#v, %v", tags, err)
			}
			items, total, err := target.Search(ctx, SearchOptions{TagID: tags[0].ID})
			if err != nil || total != 1 || items[0].ID <= 2 || items[0].Text != "hello world" {
				t.Fatalf("恢复后的关联 = %#v, %d, %v", items, total, err)
			}
		})
	}
}

func TestImportedMixedTagPersistsBeyondPreviewOrder(t *testing.T) {
	ctx := t.Context()
	source := newExportTestStore(t)
	const mixed = "导入Import混合tag"
	if err := source.changeItemTag(ctx, 1, 0, mixed, true); err != nil {
		t.Fatal(err)
	}
	var raw bytes.Buffer
	if _, err := source.StreamExport(ctx, ExportScope{Mode: "full"}, &raw); err != nil {
		t.Fatal(err)
	}

	target := newExportTestStore(t)
	previous := []string{"甲Alpha", "乙Beta", "丙Gamma"}
	for _, name := range previous {
		if err := target.changeItemTag(ctx, 1, 0, name, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := target.ImportFullJSONReader(ctx, bytes.NewReader(raw.Bytes())); err != nil {
		t.Fatal(err)
	}
	found, err := target.findTags(ctx, mixed, false, false, 0, 0)
	if err != nil || len(found) != 1 {
		t.Fatalf("导入后的混合标签候选 = %#v, %v", found, err)
	}
	mixedID := found[0].ID
	if err := target.changeItemTag(ctx, 1, 0, mixed, true); err != nil {
		t.Fatal(err)
	}

	items, total, err := target.Search(ctx, SearchOptions{TagID: mixedID, Limit: 50})
	if err != nil || total != 2 {
		t.Fatalf("导入标签筛选 = %#v, %d, %v", items, total, err)
	}
	if err := target.attachHistoryTags(ctx, items, true); err != nil {
		t.Fatal(err)
	}
	var local *StoredItem
	for i := range items {
		if items[i].ID == 1 {
			local = &items[i]
		}
	}
	if local == nil || len(local.Tags) != 4 {
		t.Fatalf("已有三条标签的记录关联 = %#v", local)
	}
	for i, name := range previous {
		if local.Tags[i].Name != name {
			t.Fatalf("标签顺序第 %d 项 = %q，期望 %q", i, local.Tags[i].Name, name)
		}
	}
	if local.Tags[3].Name != mixed {
		t.Fatalf("旧前三项预览会隐藏的新增标签位置 = %#v", local.Tags)
	}

	server, auth, session := newMaskTestServer(t, target)
	auth.GrantSecondaryAuth(session, 1)
	request := httptest.NewRequest(http.MethodGet, "/?tag_id="+strconv.FormatInt(mixedID, 10), nil)
	request.AddCookie(&http.Cookie{Name: sessionCookieName, Value: session})
	response := httptest.NewRecorder()
	server.handleSearch(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("搜索响应 = %d %s", response.Code, response.Body.String())
	}
	var body struct {
		Items []struct {
			ID   int64 `json:"id"`
			Tags []struct {
				Name string `json:"name"`
			} `json:"tags"`
		} `json:"items"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	var responseTags []string
	for _, item := range body.Items {
		if item.ID != 1 {
			continue
		}
		for _, tag := range item.Tags {
			responseTags = append(responseTags, tag.Name)
		}
	}
	if !slices.Equal(responseTags, append(slices.Clone(previous), mixed)) {
		t.Fatalf("搜索响应中的完整标签 = %#v", responseTags)
	}
}

func BenchmarkItemTagSearch(b *testing.B) {
	for _, size := range []int{100_000, 1_000_000} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			store, err := OpenStore(StoreOptions{DataDir: b.TempDir()})
			if err != nil {
				b.Fatal(err)
			}
			b.Cleanup(func() { _ = store.Close() })
			ctx := context.Background()
			if err := store.Save(ctx, ClipboardItem{
				RecordType: RecordTypeContent, Kind: "text", Format: "CF_UNICODETEXT",
				Text: "synthetic history benchmark", MetaJSON: "{}",
			}); err != nil {
				b.Fatal(err)
			}
			if _, err := store.db.ExecContext(ctx, `INSERT INTO clipboard_items BY NAME
				SELECT i.* EXCLUDE (id) FROM clipboard_items i, range(?)`, size-1); err != nil {
				b.Fatal(err)
			}
			if _, err := store.db.ExecContext(ctx, `INSERT INTO tags(name) SELECT '标签 ' || n FROM range(1000) AS r(n)`); err != nil {
				b.Fatal(err)
			}
			if _, err := store.db.ExecContext(ctx, `INSERT INTO item_tags
				SELECT id, 1 + (id // 20) % 1000 FROM clipboard_items WHERE id % 20 = 0`); err != nil {
				b.Fatal(err)
			}
			b.Run("模糊候选", func(b *testing.B) {
				measureTagSearch(b, func() error {
					_, err := store.findTags(ctx, "标签 50", true, false, 0, 0)
					return err
				})
			})
			b.Run("精确筛选首屏含总数", func(b *testing.B) {
				measureTagSearch(b, func() error {
					items, _, err := store.Search(ctx, SearchOptions{TagID: 50, Limit: 50})
					if err != nil {
						return err
					}
					return store.attachHistoryTags(ctx, items, false)
				})
			})
		})
	}
}

func measureTagSearch(b *testing.B, run func() error) {
	if err := run(); err != nil {
		b.Fatal(err)
	}
	samples := make([]time.Duration, b.N)
	b.ResetTimer()
	for i := range samples {
		start := time.Now()
		if err := run(); err != nil {
			b.Fatal(err)
		}
		samples[i] = time.Since(start)
	}
	b.StopTimer()
	slices.Sort(samples)
	b.ReportMetric(float64(samples[(len(samples)*95-1)/100].Microseconds())/1000, "p95-ms")
}
