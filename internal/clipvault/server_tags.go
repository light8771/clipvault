package clipvault

import (
	"errors"
	"net/http"
	"strings"
)

func (s *SearchServer) canReadSensitiveTags(r *http.Request) bool {
	return !s.auth.HasSecondaryPassword(s.cfgMgr.Get()) || s.auth.HasSecondaryAuth(GetSessionToken(r))
}

func (s *SearchServer) handleItemTags(w http.ResponseWriter, r *http.Request) {
	id, err := parseOptionalPositiveInt64(r.URL.Query().Get("item_id"), "item_id")
	if err != nil || id == 0 {
		s.writeAPIError(w, http.StatusBadRequest, "invalid_item_id", s.i18nT("api.error.invalid_item_id", nil), err)
		return
	}
	includeSensitive, ok := s.authorizeTagItemAccess(w, r, id)
	if !ok {
		return
	}
	items := []StoredItem{{ID: id, RecordType: RecordTypeContent}}
	if err := s.store.attachHistoryTags(r.Context(), items, includeSensitive); err != nil {
		s.writeError(w, err)
		return
	}
	s.writeJSON(w, map[string]any{"tags": items[0].Tags})
}

func (s *SearchServer) handleFindTags(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	name := strings.TrimSpace(query.Get("name"))
	fuzzy, err := parseOptionalFlag(query.Get("fuzzy"), "fuzzy")
	if err != nil || !validTagName(name) {
		s.writeAPIError(w, http.StatusBadRequest, "invalid_tag", s.i18nT("history.tags.invalid", nil), err)
		return
	}
	offset, err := parseOptionalInt(query.Get("offset"), "offset", 0, int(^uint(0)>>1)-50)
	if err != nil {
		s.writeAPIError(w, http.StatusBadRequest, "invalid_offset", s.i18nT("api.error.invalid_search_parameters", nil), err)
		return
	}
	latestN := 0
	if s.license != nil && !s.license.CanUsePaidFeatures() {
		latestN = FreeTierVisibleLimit
	}
	tags, err := s.store.findTags(r.Context(), name, fuzzy, s.canReadSensitiveTags(r), latestN, offset)
	if err != nil {
		s.writeError(w, err)
		return
	}
	hasMore := len(tags) > 50
	if hasMore {
		tags = tags[:50]
	}
	s.writeJSON(w, map[string]any{"tags": tags, "hasMore": hasMore})
}

func (s *SearchServer) handleChangeItemTag(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ItemID int64   `json:"itemId"`
		TagID  int64   `json:"tagId"`
		Name   *string `json:"name"`
	}
	if err := decodeJSONRequest(w, r, &req, 8<<10); err != nil {
		s.writeAPIError(w, http.StatusBadRequest, "invalid_json", s.i18nT("api.error.invalid_json", nil), err)
		return
	}
	name := ""
	if req.Name != nil {
		name = strings.TrimSpace(*req.Name)
	}
	if req.ItemID <= 0 || req.TagID < 0 || (req.Name == nil && req.TagID == 0) || (req.Name != nil && !validTagName(name)) {
		s.writeAPIError(w, http.StatusBadRequest, "invalid_tag", s.i18nT("history.tags.invalid", nil), nil)
		return
	}
	includeSensitive, ok := s.authorizeTagItemAccess(w, r, req.ItemID)
	if !ok {
		return
	}
	err := s.store.changeItemTag(r.Context(), req.ItemID, req.TagID, name, includeSensitive)
	switch {
	case errors.Is(err, errTagSecondaryRequired):
		s.writeAPIError(w, http.StatusForbidden, "secondary_required", s.i18nT("apijs.secondary_required", nil), nil)
	case err != nil:
		s.writeItemLookupError(w, err)
	default:
		s.writeJSON(w, map[string]any{"ok": true})
	}
}

func (s *SearchServer) authorizeTagItemAccess(w http.ResponseWriter, r *http.Request, id int64) (bool, bool) {
	item, err := s.store.GetByID(r.Context(), id)
	if err != nil {
		s.writeItemLookupError(w, err)
		return false, false
	}
	if item.RecordType != RecordTypeContent {
		s.writeItemLookupError(w, ErrItemNotFound)
		return false, false
	}
	if s.enforceFreeWindow(w, r, id) {
		return false, false
	}
	if item.Sensitive {
		ok := s.authorizeSecondaryRequest(w, r)
		return ok, ok
	}
	return s.canReadSensitiveTags(r), true
}
