package clipvault

import (
	"context"
	"errors"
	"testing"

	"clipboard_ext/internal/clipvault/domain"
)

func TestLatestWindowProjectionsKeepContentAndAllSemantics(t *testing.T) {
	ctx := context.Background()
	store, err := OpenStore(StoreOptions{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Save(ctx, ClipboardItem{RecordType: RecordTypeContent, Kind: domain.KindText, Format: domain.FormatUnicodeText, Text: "old content"}); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(ctx, ClipboardItem{RecordType: RecordTypeEvent, EventCode: domain.EventClipboardEmpty}); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(ctx, ClipboardItem{RecordType: RecordTypeContent, Kind: domain.KindText, Format: domain.FormatUnicodeText, Text: "new content"}); err != nil {
		t.Fatal(err)
	}

	content, total, err := store.Search(ctx, SearchOptions{Limit: 10, RestrictToLatestN: 2})
	if err != nil || total != 2 || len(content) != 2 {
		t.Fatalf("content window total=%d len=%d err=%v", total, len(content), err)
	}
	for _, item := range content {
		if item.RecordType != RecordTypeContent {
			t.Fatalf("content window included event: %#v", item)
		}
	}
	all, total, err := store.Search(ctx, SearchOptions{Limit: 10, IncludeAllRecords: true, RestrictToLatestN: 2})
	if err != nil || total != 2 || len(all) != 2 {
		t.Fatalf("all window total=%d len=%d err=%v", total, len(all), err)
	}
	if all[0].RecordType != RecordTypeContent || all[1].RecordType != RecordTypeEvent {
		t.Fatalf("all window projection changed: %#v", all)
	}
}

func TestPublicClipboardScopeMatchesContentSearchWithEvents(t *testing.T) {
	ctx := context.Background()
	store, err := OpenStore(StoreOptions{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	for i, text := range []string{"outside", "visible oldest", "private", "visible newest"} {
		if err := store.Save(ctx, ClipboardItem{RecordType: RecordTypeContent, Kind: domain.KindText,
			Format: domain.FormatUnicodeText, Text: text, Sensitive: i == 2}); err != nil {
			t.Fatal(err)
		}
		if err := store.Save(ctx, ClipboardItem{RecordType: RecordTypeEvent, EventCode: domain.EventClipboardEmpty}); err != nil {
			t.Fatal(err)
		}
	}
	all, err := exportAll(ctx, store.db)
	if err != nil {
		t.Fatal(err)
	}
	for _, window := range []int{3, 0} {
		visible, _, err := store.Search(ctx, SearchOptions{Limit: 100, RestrictToLatestN: window})
		if err != nil {
			t.Fatal(err)
		}
		wantCount := 2
		if window == 0 {
			wantCount = 3
		}
		if len(visible) != wantCount {
			t.Fatalf("window %d search returned %d items, want %d", window, len(visible), wantCount)
		}
		ids := map[int64]bool{}
		for _, item := range visible {
			ids[item.ID] = true
		}
		for _, item := range all {
			got, err := store.getPublicClipboardItem(ctx, item.ID, window)
			if ids[item.ID] {
				if err != nil || got.Text != item.Text {
					t.Fatalf("visible item %d cannot restore in window %d: %+v %v", item.ID, window, got, err)
				}
			} else if !errors.Is(err, ErrItemNotFound) {
				t.Fatalf("hidden/event item %d accessible in window %d: %v", item.ID, window, err)
			}
		}
	}
}
