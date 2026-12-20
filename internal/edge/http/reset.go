package api

import (
	"fmt"
	"log/slog"
	"net/http"

	"nadir/internal/edge/http/respond"
)

type resetDocumentsResponse struct {
	Deleted bool   `json:"deleted"`
	Error   string `json:"error,omitempty"`
}

// ResetDocuments clears the document index, its cache and the last import summary.
func (d *dependencies) ResetDocuments(w http.ResponseWriter, r *http.Request) {
	if d.reset == nil {
		d.log.Error("document reset unavailable")
		respond.JSON(w, http.StatusServiceUnavailable, resetDocumentsResponse{Error: "delete is unavailable"})
		return
	}
	if err := d.reset(r.Context()); err != nil {
		d.log.Error("document reset failed", slog.Any("error", err))
		msg := fmt.Sprintf("delete failed: %s", err.Error())
		respond.JSON(w, http.StatusInternalServerError, resetDocumentsResponse{Error: msg})
		return
	}
	d.importMu.Lock()
	d.lastImport = nil
	d.importMu.Unlock()

	respond.JSON(w, http.StatusOK, resetDocumentsResponse{Deleted: true})
}
