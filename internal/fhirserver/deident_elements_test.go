package fhirserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SanteonNL/fenix/internal/deident"
)

// With de-identification on, _elements decides which elements are checked
// against the ruleset, so every other element must be trimmed from the
// output: otherwise it leaves unchecked and untransformed.
func TestSearch_ElementsWithDeidentificationReleasesOnlyCheckedElements(t *testing.T) {
	s := simServer(t, 3, 0)
	s.deidentKey = []byte("test-key")
	s.deidentRuleset = &deident.Ruleset{Id: "test", Rule: []deident.Rule{
		{Path: "Patient.id", Action: deident.ActionHash, Algorithm: "hmac-sha256"},
		{Path: "Patient.gender", Action: deident.ActionNone, ExceptionReason: "test"},
	}}

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/r4/Patient?_elements=gender", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("search: %d %s", rec.Code, rec.Body.String())
	}
	var bundle struct {
		Entry []struct{ Resource map[string]interface{} }
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &bundle); err != nil {
		t.Fatal(err)
	}
	if len(bundle.Entry) == 0 {
		t.Fatal("expected patients")
	}
	for _, entry := range bundle.Entry {
		for element := range entry.Resource {
			switch element {
			case "resourceType", "id", "meta", "gender":
			default:
				t.Errorf("element %q was released without being checked against the ruleset", element)
			}
		}
		if id, _ := entry.Resource["id"].(string); len(id) != 64 {
			t.Errorf("Patient.id should be hashed, got %q", id)
		}
	}
}
