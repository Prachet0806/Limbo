package admin

import (
	"encoding/csv"
	"errors"
	"net/http"
	"strings"
)

const reconcileLimit = 1000

// reconcile applies operator decisions from CSV rows of key, outcome and reason.
// It checks every row before it changes anything, then reports each row separately.
func (a *API) reconcile(w http.ResponseWriter, r *http.Request) {
	route := r.URL.Query().Get("route")
	if route == "" {
		jsonError(w, "missing_route", http.StatusBadRequest)
		return
	}
	reader := csv.NewReader(http.MaxBytesReader(w, r.Body, 1<<20))
	reader.FieldsPerRecord = 3
	rows, err := reader.ReadAll()
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) || len(rows) > reconcileLimit {
		jsonError(w, "too_many_decisions", http.StatusRequestEntityTooLarge)
		return
	}
	if err != nil || len(rows) == 0 {
		jsonError(w, "invalid_decisions", http.StatusBadRequest)
		return
	}
	for _, row := range rows {
		row[2] = strings.TrimSpace(row[2])
		if row[0] == "" || (row[1] != "confirmed" && row[1] != "failed") || row[2] == "" || len(row[2]) > 512 {
			jsonError(w, "invalid_decisions", http.StatusBadRequest)
			return
		}
	}
	type result struct {
		Row         int    `json:"row"`
		OperationID string `json:"operation_id,omitempty"`
		Outcome     string `json:"outcome,omitempty"`
		Error       string `json:"error,omitempty"`
	}
	results := make([]result, len(rows))
	for i, row := range rows {
		operation, err := a.store.GetByKey(r.Context(), route, row[0])
		if err == nil {
			err = a.decide(r.Context(), operation, row[1], row[2])
		}
		results[i] = result{Row: i + 1, OperationID: operation.ID, Outcome: row[1]}
		if err != nil {
			results[i].Outcome = ""
			results[i].Error, _ = failure(err)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
}
