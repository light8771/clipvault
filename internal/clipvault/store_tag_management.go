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

const managedTagVisibleFloor = `COALESCE((
	SELECT id FROM clipboard_items WHERE record_type = 'content' ORDER BY id DESC LIMIT 1 OFFSET ?
), 0)`

func (s *Store) listManagedTags(ctx context.Context, name string, latestN, offset int) ([]managedTag, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT t.id, t.name, COUNT(*) FROM tags t
		JOIN item_tags l ON l.tag_id = t.id
		WHERE t.name ILIKE ? ESCAPE '\' AND (? = 0 OR l.item_id >= `+managedTagVisibleFloor+`)
		GROUP BY t.id, t.name ORDER BY t.name, t.id LIMIT 51 OFFSET ?`,
		"%"+escapeLike(name)+"%", latestN, max(0, latestN-1), offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tags := make([]managedTag, 0)
	for rows.Next() {
		var tag managedTag
		if err := rows.Scan(&tag.ID, &tag.Name, &tag.Items); err != nil {
			return nil, err
		}
		tags = append(tags, tag)
	}
	return tags, rows.Err()
}

// changeManagedTag changes the shared name or removes all associations in one transaction.
func (s *Store) changeManagedTag(ctx context.Context, id int64, name *string, latestN int) error {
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
	var total, visible int64
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*), COUNT(*) FILTER
		(WHERE ? = 0 OR item_id >= `+managedTagVisibleFloor+`) FROM item_tags WHERE tag_id = ?`,
		latestN, max(0, latestN-1), id).Scan(&total, &visible); err != nil {
		return err
	}
	if visible == 0 {
		return ErrItemNotFound
	}
	if visible != total {
		return errTagOutsideWindow
	}
	if name == nil {
		if _, err := tx.ExecContext(ctx, `DELETE FROM item_tags WHERE tag_id = ?`, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM tags WHERE id = ?`, id); err != nil {
			return err
		}
	} else {
		var duplicate bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM tags t JOIN item_tags l ON l.tag_id = t.id
			WHERE t.name = ? AND t.id <> ?)`, *name, id).Scan(&duplicate); err != nil {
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
