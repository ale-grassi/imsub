package webapp

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
)

const maxJSONBodyBytes = 64 << 10

var errTrailingJSON = errors.New("trailing data after json body")

type apiErrorBody struct {
	Error       string `json:"error"`
	BotUsername string `json:"bot_username,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeAPIError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, apiErrorBody{Error: code})
}

func writeAPIErrorWithBot(w http.ResponseWriter, status int, code, botUsername string) {
	writeJSON(w, status, apiErrorBody{Error: code, BotUsername: botUsername})
}

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("decode json body: %w", err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errTrailingJSON
	}
	return nil
}
