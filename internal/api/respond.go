package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"

	"github.com/Eltonmaster/rmab-prowlarr-shim/internal/hydra"
)

const jsonContentType = "application/json; charset=utf-8"

// writeJSON writes v as a JSON body with the given status.
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", jsonContentType)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// writeJSONError writes {"message": message}, the error shape RMAB shows.
func writeJSONError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, struct {
		Message string `json:"message"`
	}{message})
}

// writeHydraError maps a failed call to Hydra to a response and logs it
// without secrets.
func (h *Handler) writeHydraError(w http.ResponseWriter, r *http.Request, op string, err error) {
	status, message := hydraErrorResponse(err)
	h.opts.Logger.Log(r.Context(), levelFor(r, err), "nzbhydra2 call failed",
		"op", op, "status", status, "error", safeError(err))
	writeJSONError(w, status, message)
}

// hydraErrorResponse returns the status and client-facing message for err:
// 504 on timeout, 502 otherwise (with a dedicated message for a rejected key).
func hydraErrorResponse(err error) (int, string) {
	var herr *hydra.Error
	switch {
	case errors.As(err, &herr) && herr.IsAuth():
		return http.StatusBadGateway, "NZBHydra2 rejected the API key"
	case isTimeout(err):
		return http.StatusGatewayTimeout, "NZBHydra2 did not answer in time"
	case herr != nil && herr.Message != "":
		return http.StatusBadGateway, "NZBHydra2 error: " + herr.Message
	default:
		return http.StatusBadGateway, "NZBHydra2 request failed"
	}
}

func isTimeout(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var nerr net.Error
	return errors.As(err, &nerr) && nerr.Timeout()
}

// safeError describes err for the log. A *url.Error quotes the request URL,
// which holds Hydra's API key, so only its operation and cause are kept.
func safeError(err error) string {
	var herr *hydra.Error
	if errors.As(err, &herr) {
		return herr.Error()
	}
	var uerr *url.Error
	if errors.As(err, &uerr) {
		return uerr.Op + ": " + safeError(uerr.Err)
	}
	return err.Error()
}

// levelFor logs failures caused by the client going away at debug level.
func levelFor(r *http.Request, err error) slog.Level {
	if errors.Is(err, context.Canceled) && r.Context().Err() != nil {
		return slog.LevelDebug
	}
	return slog.LevelWarn
}
