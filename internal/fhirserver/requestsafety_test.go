// Tests that a request FENIX cannot evaluate exactly is refused rather than
// answered with more data than was asked for, that a read returns one
// resource, and that finished exports expire.
package fhirserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/SanteonNL/fenix/internal/deident"
)

// serve runs one request against handler and returns the recorded response.
func serve(handler http.Handler, method, target string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(method, target, nil))
	return recorder
}

// expectRefusal fails the test unless response is a 400 OperationOutcome that
// names parameter and does not repeat secretValue.
func expectRefusal(t *testing.T, response *httptest.ResponseRecorder, parameter, secretValue string) {
	t.Helper()
	body := response.Body.String()
	if response.Code != http.StatusBadRequest {
		t.Fatalf("want 400, got %d %s", response.Code, body)
	}
	if !strings.Contains(body, "OperationOutcome") || !strings.Contains(body, parameter) {
		t.Fatalf("want an OperationOutcome naming %q, got %s", parameter, body)
	}
	if secretValue != "" && strings.Contains(body, secretValue) {
		t.Fatalf("the refusal repeats the parameter value: %s", body)
	}
}

func TestSearch_UnsupportedModifierIsRefused(t *testing.T) {
	server := simServer(t, 3, 4)
	handler := server.Handler()

	for _, target := range []string{
		"/r4/Observation?status:not=entered-in-error",
		"/r4/Observation?status:missing=true",
		"/r4/Observation?code:text=entered-in-error",
	} {
		parameter := strings.SplitN(strings.TrimPrefix(target, "/r4/Observation?"), "=", 2)[0]
		expectRefusal(t, serve(handler, http.MethodGet, target), parameter, "entered-in-error")
	}

	// Through _typeFilter an ignored modifier would export every Observation.
	groupID := createPerfGroup(t, handler, "Observation?status=final")
	expectRefusal(t, serve(handler, http.MethodPost, "/r4/Group/"+groupID+"/$export?_type=Observation&_typeFilter=Observation%3Fstatus%3Anot%3Dentered-in-error"),
		"status:not", "entered-in-error")

	// Likewise a member-filter would make every patient a member.
	groupID = createPerfGroup(t, handler, "Observation?status:not=entered-in-error")
	expectRefusal(t, serve(handler, http.MethodGet, "/r4/Group/"+groupID), "status:not", "entered-in-error")
}

func TestSearch_SupportedModifiersAreNotRefused(t *testing.T) {
	lookup := func(resourceType, code string) (string, string, bool) {
		switch code {
		case "code":
			return "code", "token", true
		case "subject":
			return "subject", "reference", true
		}
		return "", "", false
	}
	params := map[string]string{"code:in": "url", "code:not-in": "url", "subject:Patient.gender": "male", "status": "final"}
	if parameter, unsupported := unsupportedModifierParam("Observation", params, nil, lookup); unsupported {
		t.Fatalf("%q was refused", parameter)
	}
	if _, unsupported := unsupportedModifierParam("Observation", map[string]string{"code:not": "x"}, map[string]bool{"code:not": true}, lookup); unsupported {
		t.Fatal("a modifier the SQL pushes down was refused")
	}
}

func TestSearch_RepeatedParameterIsRefused(t *testing.T) {
	server := simServer(t, 3, 4)
	handler := server.Handler()

	expectRefusal(t, serve(handler, http.MethodGet, "/r4/Observation?date=ge2023-10-01&date=le2023-10-02"), "date", "2023-10")

	if _, _, err := parseMemberFilter("Observation?date=ge2023-10-01&date=le2023-10-02"); err == nil {
		t.Fatal("a member-filter with a repeated parameter was accepted")
	}

	groupID := createPerfGroup(t, handler, "Observation?status=final")
	expectRefusal(t, serve(handler, http.MethodPost, "/r4/Group/"+groupID+"/$export?_type=Patient&_type=Observation"), "_type", "")
	expectRefusal(t, serve(handler, http.MethodPost, "/r4/Group/"+groupID+"/$export?_type=Observation&_typeFilter=Observation%3Fstatus%3Dfinal%26status%3Dpreliminary"), "status", "preliminary")
}

func TestRead_ReturnsTheResourceWithThatID(t *testing.T) {
	server := simServer(t, 3, 4)
	handler := server.Handler()

	searched := serve(handler, http.MethodGet, "/r4/Observation")
	var bundle struct {
		Entry []struct{ Resource map[string]interface{} }
	}
	if err := json.Unmarshal(searched.Body.Bytes(), &bundle); err != nil || len(bundle.Entry) < 2 {
		t.Fatalf("search: %d %s", searched.Code, searched.Body.String())
	}
	observationID, _ := bundle.Entry[1].Resource["id"].(string)

	for resourceType, id := range map[string]string{"Observation": observationID, "Patient": "P000002"} {
		response := serve(handler, http.MethodGet, "/r4/"+resourceType+"/"+id)
		if response.Code != http.StatusOK {
			t.Fatalf("read %s: %d %s", resourceType, response.Code, response.Body.String())
		}
		var resource map[string]interface{}
		if err := json.Unmarshal(response.Body.Bytes(), &resource); err != nil {
			t.Fatal(err)
		}
		if resource["resourceType"] != resourceType || resource["id"] != id {
			t.Fatalf("read %s: want the resource with the requested id, got %s/%v", resourceType, resource["resourceType"], resource["id"])
		}
	}

	if response := serve(handler, http.MethodGet, "/r4/Patient/P999999"); response.Code != http.StatusNotFound || !strings.Contains(response.Body.String(), "OperationOutcome") {
		t.Fatalf("read of an unknown id: want a 404 OperationOutcome, got %d %s", response.Code, response.Body.String())
	}
}

func TestRead_IsDeidentifiedLikeASearch(t *testing.T) {
	server := simServer(t, 3, 0)
	server.deidentKey = []byte("test-key")
	server.deidentRuleset = &deident.Ruleset{Id: "test", Rule: []deident.Rule{
		{Path: "Patient.id", Action: deident.ActionHash, Algorithm: "hmac-sha256"},
		{Path: "Patient.gender", Action: deident.ActionNone, ExceptionReason: "test"},
	}}

	response := serve(server.Handler(), http.MethodGet, "/r4/Patient/P000002?_elements=gender")
	if response.Code != http.StatusOK {
		t.Fatalf("read: %d %s", response.Code, response.Body.String())
	}
	var patient map[string]interface{}
	if err := json.Unmarshal(response.Body.Bytes(), &patient); err != nil {
		t.Fatal(err)
	}
	if id, _ := patient["id"].(string); len(id) != 64 {
		t.Fatalf("Patient.id should be hashed, got %q", id)
	}
	if _, released := patient["birthDate"]; released {
		t.Fatal("an element outside _elements was released")
	}
}

func TestDeidentify_RefusesAnUntypedResource(t *testing.T) {
	server := newTestServer()
	server.deidentKey = []byte("test-key")
	server.deidentRuleset = &deident.Ruleset{Id: "test", Rule: []deident.Rule{
		{Path: "Patient.id", Action: deident.ActionHash, Algorithm: "hmac-sha256"},
	}}
	// Raw JSON did not come out of the converter: no field of it is walked, so
	// without the check it would be released with the id unhashed.
	rawPatient := json.RawMessage(`{"resourceType":"Patient","id":"P000001"}`)
	if err := server.deidentifyWithRunID([]interface{}{rawPatient}, nil, "run"); err == nil {
		t.Fatal("an untyped resource was passed on instead of refused")
	}
}

func TestRemoveExpiredExports_RemovesFinishedJobsAfterRetention(t *testing.T) {
	server := newTestServer()
	now := time.Now()
	expiredSpool := t.TempDir()
	server.exports = map[string]*exportJob{
		"expired": {state: exportComplete, finishedAt: now.Add(-exportRetention - time.Minute), spoolDir: expiredSpool, ownsSpool: true},
		"failed":  {state: exportFailed, finishedAt: now.Add(-exportRetention - time.Minute)},
		"recent":  {state: exportComplete, finishedAt: now.Add(-time.Minute)},
		"running": {state: exportRunning},
	}

	server.removeExpiredExports(now)

	for _, kept := range []string{"recent", "running"} {
		if _, ok := server.exports[kept]; !ok {
			t.Errorf("job %q was removed before its retention ended", kept)
		}
	}
	for _, removed := range []string{"expired", "failed"} {
		if _, ok := server.exports[removed]; ok {
			t.Errorf("job %q outlived its retention", removed)
		}
	}
	if _, err := os.Stat(expiredSpool); !os.IsNotExist(err) {
		t.Errorf("the spool of an expired job was kept: %v", err)
	}
}
