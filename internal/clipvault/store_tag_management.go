package clipvault

import (
	"context"
	"errors"

	"clipboard_ext/internal/clipvault/domain"
)

var (
	errTagNameExists    = errors.New("tag name already exists")
	errTagOutsideWindow = errors.New("tag has records outside the visible window")
)

type managedTag struct {
	domain.ItemTag
	Items int64 `json:"items"`
}

type tagVisibilityStat struct {
	domain.ItemTag
	Total   int64
	Visible int64
}

func (s *Store) tagVisibilityStats(ctx context.Context, name string, fuzzy, includeSensitive bool, latestN, offset int) ([]tagVisibilityStat, error) {
	match := "name = ?"
	matchValue := name
	if fuzzy {
		match = `name ILIKE ? ESCAPE '\'`
		matchValue = "%" + escapeLike(name) + "%"
	}
	windowCondition, windowArgs := latestWindowOptionalCondition("i.id", domain.HistoryRecordContent, latestN)
	query := `WITH ` + reliableTagsScanCTE + `, matching_tags AS MATERIALIZED (
		SELECT id, name FROM tags_scan WHERE ` + match + `
	), ` + reliableItemTagsScanCTE + `, link_stats AS MATERIALIZED (
		SELECT l.tag_id,
			COUNT(*) AS total_links,
			COUNT(*) FILTER (
				WHERE i.id IS NOT NULL
					AND (? OR NOT i.sensitive)
					AND ` + windowCondition + `
			) AS visible_links
		FROM item_tags_scan l
		JOIN matching_tags mt ON mt.id = l.tag_id
		LEFT JOIN clipboard_items i ON i.id = l.item_id AND i.record_type = 'content'
		GROUP BY l.tag_id
	)
	SELECT mt.id, mt.name, COALESCE(ls.total_links, 0), COALESCE(ls.visible_links, 0)
	FROM matching_tags mt
	LEFT JOIN link_stats ls ON ls.tag_id = mt.id
	WHERE ls.tag_id IS NULL OR ls.visible_links > 0
	ORDER BY mt.name, mt.id
	LIMIT 51 OFFSET ?`
	args := []any{matchValue, includeSensitive}
	args = append(args, windowArgs...)
	args = append(args, offset)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	stats := make([]tagVisibilityStat, 0)
	for rows.Next() {
		var stat tagVisibilityStat
		if err := rows.Scan(&stat.ID, &stat.Name, &stat.Total, &stat.Visible); err != nil {
			return nil, err
		}
		stats = append(stats, stat)
	}
	return stats, rows.Err()
}

func (s *Store) listManagedTags(ctx context.Context, name string, includeSensitive bool, latestN, offset int) ([]managedTag, error) {
	stats, err := s.tagVisibilityStats(ctx, name, true, includeSensitive, latestN, offset)
	if err != nil {
		return nil, err
	}
	tags := make([]managedTag, 0, len(stats))
	for _, stat := range stats {
		tags = append(tags, managedTag{ItemTag: stat.ItemTag, Items: stat.Visible})
	}
	return tags, nil
}

// changeManagedTag changes the shared name or removes all associations in one transaction.
func (s *Store) changeManagedTag(ctx context.Context, id int64, name *string, includeSensitive bool, latestN int) error {
	if name != nil && !validTagName(*name) {
		return errInvalidTag
	}
	s.tagWriteMu.Lock()
	defer s.tagWriteMu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var tagExists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM tags WHERE id = ?)`, id).Scan(&tagExists); err != nil {
		return err
	}
	if !tagExists {
		return ErrItemNotFound
	}
	windowCondition, windowArgs := latestWindowOptionalCondition("i.id", domain.HistoryRecordContent, latestN)
	countQuery := withReliableItemTagsScan(`SELECT COUNT(*), COUNT(*) FILTER (
		WHERE i.id IS NOT NULL
			AND (? OR NOT i.sensitive)
			AND ` + windowCondition + `
	)
	FROM item_tags_scan l
	LEFT JOIN clipboard_items i ON i.id = l.item_id AND i.record_type = 'content'
	WHERE l.tag_id = ?`)
	countArgs := []any{includeSensitive}
	countArgs = append(countArgs, windowArgs...)
	countArgs = append(countArgs, id)
	var total, visible int64
	if err := tx.QueryRowContext(ctx, countQuery, countArgs...).Scan(&total, &visible); err != nil {
		return err
	}
	if total > 0 {
		if visible == 0 {
			return ErrItemNotFound
		}
		if visible != total {
			return errTagOutsideWindow
		}
	}
	if name == nil {
		if _, err := tx.ExecContext(ctx, `DELETE FROM item_tags WHERE `+itemTagVarcharKey("tag_id")+` = ?`, itemTagIDString(id)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM tags WHERE id = ?`, id); err != nil {
			return err
		}
	} else {
		var duplicate bool
		duplicateQuery := withReliableTagScans(`SELECT EXISTS(
			SELECT 1 FROM tags_scan t JOIN item_tags_scan l ON l.tag_id = t.id
			WHERE t.name = ? AND t.id <> ?)`)
		if err := tx.QueryRowContext(ctx, duplicateQuery, *name, id).Scan(&duplicate); err != nil {
			return err
		}
		if duplicate {
			return errTagNameExists
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM tags WHERE name = ? AND id <> ?`, *name, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE tags SET name = ? WHERE id = ?`, *name, id); err != nil {
			return err
		}
	}
	if err := bumpTagRevision(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}
