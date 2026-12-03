package fhirserver

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

// A search is logged with its parameter names only: their values can
// identify a patient.
func TestSearch_LogsParameterNamesNotValues(t *testing.T) {
	s := simServer(t, 3, 0)
	var logs bytes.Buffer
	s.log = zerolog.New(&logs).Level(zerolog.TraceLevel)

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/r4/Patient?_id=P000002&birthdate=ge1941-01-01", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("search: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(logs.String(), `"params":["_id","birthdate"]`) {
		t.Errorf("expected the parameter names in the log:\n%s", logs.String())
	}
	for _, value := range []string{"P000002", "1941-01-01"} {
		if strings.Contains(logs.String(), value) {
			t.Errorf("log contains search value %q:\n%s", value, logs.String())
		}
	}
}
