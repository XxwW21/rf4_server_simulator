package admin

import (
	"errors"
	"net/http"
	"strconv"

	"rf4server/internal/store"
)

func enhancementQueryLevel(r *http.Request) (level int, ok bool) {
	values, present := r.URL.Query()["targetLevel"]
	if !present {
		return 1, true
	}
	if len(values) != 1 {
		return 0, false
	}
	n, err := strconv.Atoi(values[0])
	return n, err == nil && n >= 1 && n <= store.MaxEnhancementLevel
}

func (s *Server) handleEnhancementRule(w http.ResponseWriter, r *http.Request) {
	level, ok := enhancementQueryLevel(r)
	if !ok {
		httpError(w, http.StatusBadRequest, apiMessage("admin.enhancement.level_error"))
		return
	}
	rule, err := s.db.GetEnhancementRule(r.Context(), level)
	if err != nil {
		httpError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, rule)
}

func (s *Server) handleEnhancementRules(w http.ResponseWriter, r *http.Request) {
	rules, err := s.db.GetEnhancementRules(r.Context())
	if err != nil {
		httpError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, rules)
}

func (s *Server) handleEnhancementRuleSet(w http.ResponseWriter, r *http.Request) {
	var rule store.EnhancementRule
	if err := readJSON(r, &rule); err != nil {
		httpError(w, http.StatusBadRequest, apiMessage("admin.api.invalid_parameters"))
		return
	}
	if level, ok := enhancementQueryLevel(r); !ok || (r.URL.Query().Has("targetLevel") && level != rule.TargetLevel) {
		httpError(w, http.StatusBadRequest, apiMessage("admin.enhancement.level_error"))
		return
	}
	if err := s.db.SetEnhancementRule(r.Context(), rule, adminOf(r)); err != nil {
		var invalid *store.ValidationError
		if errors.As(err, &invalid) {
			httpError(w, http.StatusBadRequest, invalid)
		} else {
			httpError(w, http.StatusInternalServerError, err)
		}
		return
	}
	writeJSON(w, rule)
}
