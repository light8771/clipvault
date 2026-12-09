package clipvault

import (
	"errors"
	"net/http"
	"strings"
)

func (s *SearchServer) managedTagWindow() int {
	if s.license != nil && !s.license.CanUsePaidFeatures() {
		return FreeTierVisibleLimit
	}
	return 0
}

func (s *SearchServer) handleListManagedTags(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	offset, err := parseOptionalInt(r.URL.Query().Get("offset"), "offset", 0, int(^uint(0)>>1)-50)
	if err != nil || (name != "" && !validTagName(name)) {
		s.writeAPIError(w, http.StatusBadRequest, "invalid_tag_search", s.i18nT("history.tags.invalid", nil), err)
		return
	}
	tags, err := s.store.listManagedTags(r.Context(), name, true, s.managedTagWindow(), offset)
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

func (s *SearchServer) handleChangeManagedTag(w http.ResponseWriter, r *http.Request) {
	id, err := parseOptionalPositiveInt64(r.URL.Query().Get("id"), "id")
	if err != nil || id == 0 {
		s.writeAPIError(w, http.StatusBadRequest, "invalid_tag_id", s.i18nT("api.error.invalid_id", nil), err)
		return
	}
	var name *string
	if r.Method == http.MethodPatch {
		var req struct {
			Name string `json:"name"`
		}
		if err := decodeJSONRequest(w, r, &req, 8<<10); err != nil {
			s.writeAPIError(w, http.StatusBadRequest, "invalid_json", s.i18nT("api.error.invalid_json", nil), err)
			return
		}
		trimmed := strings.TrimSpace(req.Name)
		name = &trimmed
	}
	err = s.store.changeManagedTag(r.Context(), id, name, true, s.managedTagWindow())
	switch {
	case errors.Is(err, errInvalidTag):
		s.writeAPIError(w, http.StatusBadRequest, "invalid_tag", s.i18nT("history.tags.invalid", nil), nil)
	case errors.Is(err, errTagNameExists):
		s.writeAPIError(w, http.StatusConflict, "tag_name_exists", s.i18nT("tags.manage.name_exists", nil), nil)
	case errors.Is(err, errTagOutsideWindow):
		s.writeAPIError(w, http.StatusPaymentRequired, "window_outside", s.i18nT("tags.manage.window_outside", nil), nil)
	case err != nil:
		s.writeItemLookupError(w, err)
	default:
		s.writeJSON(w, map[string]any{"ok": true})
	}
}
