package httpx

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestJSONAndFail(t *testing.T) {
	rec := httptest.NewRecorder()
	JSON(rec, http.StatusOK, map[string]string{"a": "b"})
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("Content-Type = %q", ct)
	}
	if body := strings.TrimSpace(rec.Body.String()); body != `{"a":"b"}` {
		t.Fatalf("тело = %s", body)
	}

	rec = httptest.NewRecorder()
	rec.Header().Set("Content-Type", "application/geo+json")
	JSON(rec, http.StatusNoContent, nil)
	if rec.Header().Get("Content-Type") != "application/geo+json" {
		t.Fatal("заранее заданный Content-Type не должен переопределяться")
	}
	if rec.Body.Len() != 0 {
		t.Fatal("nil-полезная нагрузка не должна писать тело")
	}

	rec = httptest.NewRecorder()
	Fail(rec, http.StatusNotFound, "not_found", "нет такой пробежки")
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "not_found") {
		t.Fatalf("код %d, тело %s", rec.Code, rec.Body)
	}
}

func TestDecode(t *testing.T) {
	var dst struct {
		A int `json:"a"`
	}

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"a":1}`))
	if !Decode(rec, req, &dst) || dst.A != 1 {
		t.Fatalf("корректное тело должно разбираться, получено %+v", dst)
	}

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"b":1}`))
	if Decode(rec, req, &dst) {
		t.Fatal("неизвестные поля должны отклоняться")
	}
	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("код = %d, ожидался 422", rec.Code)
	}
}
