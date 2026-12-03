package fhirserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

// A search value goes into the SQL between quotes; a quote and a semicolon in
// it must not end the literal and run a statement of its own.
func TestSearch_ValueCannotRunItsOwnStatement(t *testing.T) {
	s := simServer(t, 3, 0)
	h := s.Handler()

	search := func(query string) (status int, entries int) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/r4/Patient?"+query, nil))
		var bundle struct{ Entry []json.RawMessage }
		_ = json.Unmarshal(rec.Body.Bytes(), &bundle)
		return rec.Code, len(bundle.Entry)
	}

	injection := url.Values{"_id": {"x';DROP TABLE sim_patient;--"}}.Encode()
	if status, entries := search(injection); status != http.StatusOK || entries != 0 {
		t.Errorf("injection attempt: got status %d with %d patients, want 200 with none", status, entries)
	}
	if status, entries := search(""); status != http.StatusOK || entries != 3 {
		t.Fatalf("after the attempt: got status %d with %d patients, want 200 with 3 (table must still exist)", status, entries)
	}
}
