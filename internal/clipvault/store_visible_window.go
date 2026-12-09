package clipvault

import (
	"context"
	"fmt"

	"clipboard_ext/internal/clipvault/domain"
)

func normalizedLatestWindowLimit(latestN int) int {
	if latestN < 0 {
		return 0
	}
	return latestN
}

func latestWindowIDsSelect(recordType domain.HistoryRecordType) string {
	if recordType == "" {
		return `SELECT id FROM clipboard_items ORDER BY id DESC LIMIT ?`
	}
	return `SELECT id FROM clipboard_items WHERE record_type = ? ORDER BY id DESC LIMIT ?`
}

func latestWindowSelectArgs(recordType domain.HistoryRecordType, latestN int) []any {
	args := make([]any, 0, 2)
	if recordType != "" {
		args = append(args, recordType)
	}
	return append(args, latestN)
}

func latestWindowRequiredCondition(column string, recordType domain.HistoryRecordType, latestN int) (string, []any) {
	latestN = normalizedLatestWindowLimit(latestN)
	return column + ` IN (` + latestWindowIDsSelect(recordType) + `)`, latestWindowSelectArgs(recordType, latestN)
}

func latestWindowOptionalCondition(column string, recordType domain.HistoryRecordType, latestN int) (string, []any) {
	latestN = normalizedLatestWindowLimit(latestN)
	required, args := latestWindowRequiredCondition(column, recordType, latestN)
	return `(? = 0 OR ` + required + `)`, append([]any{latestN}, args...)
}

func (s *Store) isRecordInLatestWindow(ctx context.Context, id int64, recordType domain.HistoryRecordType, latestN int) (bool, error) {
	if recordType != domain.HistoryRecordContent && recordType != domain.HistoryRecordEvent {
		return false, fmt.Errorf("invalid record type %q", recordType)
	}
	var exists bool
	if err := s.db.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM clipboard_items WHERE id = ? AND record_type = ?)`, id, recordType).Scan(&exists); err != nil {
		return false, err
	}
	if !exists {
		return false, fmt.Errorf("%w: %d", ErrItemNotFound, id)
	}
	latestN = normalizedLatestWindowLimit(latestN)
	if latestN == 0 {
		return true, nil
	}
	condition, args := latestWindowRequiredCondition("id", recordType, latestN)
	queryArgs := append([]any{id}, args...)
	var visible bool
	err := s.db.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM clipboard_items WHERE id = ? AND `+condition+`)`, queryArgs...).Scan(&visible)
	return visible, err
}
