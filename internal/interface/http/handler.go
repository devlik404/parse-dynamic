package http

import (
	"encoding/json"
	"net/http"

	"parser-engine/internal/application/usecase"
)

/*
Handler
-------
HTTP handler adapter.
*/

type Handler struct {
	ParseUseCase *usecase.ParseFileUseCase
}

func NewHandler(parseUC *usecase.ParseFileUseCase) *Handler {
	return &Handler{
		ParseUseCase: parseUC,
	}
}

// POST /parse
func (h *Handler) Parse(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req ParseRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}

	// execute use case
	summary, err := h.ParseUseCase.Execute(r.Context(), req.command())
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"request_id": req.RequestID,
		"status":     "SUCCESS",
		"summary":    summary,
	})
}
