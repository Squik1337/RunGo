// Package httpx содержит общие помощники HTTP-слоя: единый формат ответов и
// ошибок, совпадающий со схемой Error из docs/api/openapi.yaml.
package httpx

import (
	"encoding/json"
	"log/slog"
	"net/http"
)

// Error — тело ответа с ошибкой.
type Error struct {
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Details map[string]string `json:"details,omitempty"`
}

// JSON пишет значение в ответ с указанным кодом состояния.
func JSON(w http.ResponseWriter, status int, payload any) {
	// Обработчик мог заранее задать более точный тип (например, geo+json).
	if w.Header().Get("Content-Type") == "" {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
	}
	w.WriteHeader(status)
	if payload == nil {
		return
	}
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		slog.Error("не удалось записать ответ", "err", err)
	}
}

// Fail пишет ошибку в едином формате.
func Fail(w http.ResponseWriter, status int, code, message string) {
	JSON(w, status, Error{Code: code, Message: message})
}

// Decode разбирает JSON-тело запроса, отвечая 422 при некорректном вводе.
func Decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		Fail(w, http.StatusUnprocessableEntity, "validation_failed", err.Error())
		return false
	}
	return true
}
