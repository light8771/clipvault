package clipvault

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"clipboard_ext/internal/clipvault/domain"
)

var (
	errInvalidTag           = errors.New("invalid tag name")
	errTagSecondaryRequired = errors.New("tag requires secondary authentication")
)

func validTagName(name string) bool {
	return name != "" && name == strings.TrimSpace(name) && !strings.ContainsRune(name, 0) &&
		utf8.ValidString(name) && utf8.RuneCountInString(name) <= 50
}

// 标签定义可被多条记录复用。编辑只改变当前记录的一条关联。
func (s *Store) changeItemTag(ctx context.Context, itemID, oldID int64, name string, includeSensitive bool) error {
	if name != "" && !validTagName(name) {
		return errInvalidTag
	}
	s.tagWriteMu.Lock()
	defer s.tagWriteMu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var sensitive bool
	err = tx.QueryRowContext(ctx, `SELECT sensitive FROM clipboard_items WHERE id = ? AND record_type = 'content'`, itemID).Scan(&sensitive)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrItemNotFound
	}
	if err != nil {
		return err
	}
	if sensitive && !includeSensitive {
		return errTagSecondaryRequired
	}

	if oldID > 0 {
		if name != "" {
			var unchanged bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM item_tags l JOIN tags t ON t.id = l.tag_id
				WHERE l.item_id = ? AND l.tag_id = ? AND t.name = ?)`, itemID, oldID, name).Scan(&unchanged); err != nil {
				return err
			}
			if unchanged {
				return nil
			}
		}
		result, err := tx.ExecContext(ctx, `DELETE FROM item_tags WHERE item_id = ? AND tag_id = ?`, itemID, oldID)
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count == 0 {
			return ErrItemNotFound
		}
	}
	if name != "" {
		if err := insertTagLinks(ctx, tx, []portableTagLink{{ItemID: itemID, Name: name}}); err != nil {
			return err
		}
	}
	if err := bumpTagRevision(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

func bumpTagRevision(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO settings(key,value) VALUES ('tag.revision', to_json(nextval('seq_tag_revision'))) ON CONFLICT(key) DO UPDATE SET value=excluded.value`)
	return err
}

type portableTagLink struct {
	ItemID int64  `json:"itemId"`
	Name   string `json:"name"`
}

func importItemTags(ctx context.Context, tx *sql.Tx, items []StoredItem, ids map[int64]int64) error {
	var links []portableTagLink
	for _, item := range items {
		for _, tag := range item.Tags {
			links = append(links, portableTagLink{ItemID: ids[item.ID], Name: tag.Name})
		}
	}
	return insertTagLinks(ctx, tx, links)
}

func insertTagLinks(ctx context.Context, tx *sql.Tx, links []portableTagLink) error {
	if len(links) == 0 {
		return nil
	}
	raw, err := json.Marshal(links)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO tags(name)
		SELECT DISTINCT json_extract_string(value, '$.name') FROM json_each(?) ON CONFLICT DO NOTHING`, string(raw)); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO item_tags(item_id, tag_id)
		SELECT CAST(json_extract(link.value, '$.itemId') AS BIGINT), t.id FROM json_each(?) link
		JOIN tags t ON t.name = json_extract_string(link.value, '$.name') ON CONFLICT DO NOTHING`, string(raw))
	return err
}

func (s *Store) tagRevision(ctx context.Context) (int64, error) {
	var revision int64
	err := s.db.QueryRowContext(ctx, `SELECT CAST(value AS BIGINT) FROM settings WHERE key='tag.revision'`).Scan(&revision)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	return revision, err
}

func validatePortableItemTags(item StoredItem) error {
	if len(item.Tags) > 0 && item.RecordType != domain.HistoryRecordContent {
		return errInvalidTag
	}
	seen := make(map[string]struct{}, len(item.Tags))
	for _, tag := range item.Tags {
		if tag.ID <= 0 || !validTagName(tag.Name) {
			return errInvalidTag
		}
		if _, exists := seen[tag.Name]; exists {
			return fmt.Errorf("%w: duplicate tag", errInvalidTag)
		}
		seen[tag.Name] = struct{}{}
	}
	return nil
}

const tagsForItemSQL = `COALESCE((SELECT CAST(to_json(list(struct_pack(id := t.id, name := t.name) ORDER BY t.id)) AS VARCHAR)
	FROM item_tags l JOIN tags t ON l.tag_id = t.id WHERE l.item_id = clipboard_items.id), '[]')`

func scanExportItem(row rowScanner, item *StoredItem) error {
	state := storedItemScanState{}
	var raw string
	if err := row.Scan(append(storedItemScanDest(item, &state), &raw)...); err != nil {
		return err
	}
	if err := finishStoredItemScan(item, state); err != nil {
		return err
	}
	return json.Unmarshal([]byte(raw), &item.Tags)
}

func itemTagsJSON(tags []domain.ItemTag) string {
	if len(tags) == 0 {
		return "[]"
	}
	raw, _ := json.Marshal(tags)
	return string(raw)
}

// 仅在 Web 列表需要标签时读取这一页的关联。
func (s *Store) attachHistoryTags(ctx context.Context, items []StoredItem, includeSensitive bool) error {
	positions := make(map[int64]int, len(items))
	ids := make([]int64, 0, len(items))
	for i, item := range items {
		if item.RecordType == domain.HistoryRecordContent && (includeSensitive || !item.Sensitive) {
			ids = append(ids, item.ID)
			positions[item.ID] = i
		}
	}
	if len(ids) == 0 {
		return nil
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT l.item_id, t.id, t.name FROM item_tags l
		JOIN tags t ON t.id = l.tag_id JOIN clipboard_items i ON i.id = l.item_id
		WHERE l.item_id IN (SELECT CAST(value AS BIGINT) FROM json_each(?)) AND (? OR NOT i.sensitive)
		ORDER BY l.item_id, t.id`, string(raw), includeSensitive)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var itemID int64
		var tag domain.ItemTag
		if err := rows.Scan(&itemID, &tag.ID, &tag.Name); err != nil {
			return err
		}
		pos := positions[itemID]
		items[pos].Tags = append(items[pos].Tags, tag)
	}
	return rows.Err()
}

func (s *Store) findTags(ctx context.Context, name string, fuzzy, includeSensitive bool, latestN, offset int) ([]domain.ItemTag, error) {
	match := "t.name = ?"
	if fuzzy {
		match = `t.name ILIKE ? ESCAPE '\'`
		name = "%" + escapeLike(name) + "%"
	}
	rows, err := s.db.QueryContext(ctx, `SELECT t.id, t.name FROM tags t
		WHERE `+match+` AND EXISTS (
			SELECT 1 FROM item_tags l JOIN clipboard_items i ON i.id = l.item_id
			WHERE l.tag_id = t.id AND (? OR NOT i.sensitive)
			AND (? = 0 OR i.id >= COALESCE((
				SELECT id FROM clipboard_items WHERE record_type = 'content' ORDER BY id DESC LIMIT 1 OFFSET ?
			), 0))
		) ORDER BY t.name, t.id LIMIT 51 OFFSET ?`, name, includeSensitive, latestN, max(0, latestN-1), offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tags := make([]domain.ItemTag, 0)
	for rows.Next() {
		var tag domain.ItemTag
		if err := rows.Scan(&tag.ID, &tag.Name); err != nil {
			return nil, err
		}
		tags = append(tags, tag)
	}
	return tags, rows.Err()
}
