package clipvault

import "strconv"

const reliableItemTagsScanCTE = `item_tags_scan AS MATERIALIZED (
	SELECT item_id, tag_id FROM item_tags OFFSET 0
)`

const reliableTagsScanCTE = `tags_scan AS MATERIALIZED (
	SELECT id, name FROM tags OFFSET 0
)`

func withReliableItemTagsScan(query string) string {
	return `WITH ` + reliableItemTagsScanCTE + ` ` + query
}

func withReliableTagScans(query string) string {
	return `WITH ` + reliableItemTagsScanCTE + `, ` + reliableTagsScanCTE + ` ` + query
}

func itemTagVarcharKey(column string) string {
	return `CAST(` + column + ` AS VARCHAR)`
}

func itemTagIDString(id int64) string {
	return strconv.FormatInt(id, 10)
}

func itemTagIDEqualsCondition(column string, id int64) (string, any) {
	return itemTagVarcharKey(column) + ` = ?`, itemTagIDString(id)
}
