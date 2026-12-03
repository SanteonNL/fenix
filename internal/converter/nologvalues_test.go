package converter

import (
	"bytes"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

// A resource that fails validation is logged without its id or any of its
// values, at every level: the id is often a patient number.
func TestBuildResourceLogsNoPatientValues(t *testing.T) {
	const patientNumber = "P123456"
	const birthDate = "1984-07-23"

	var logs bytes.Buffer
	fc := NewFHIRConverter(nil, zerolog.New(&logs).Level(zerolog.TraceLevel), nil, nil)
	rows := ResourceResult{"Patient": {{ID: "1", Data: map[string]interface{}{
		"id":        patientNumber,
		"birthDate": birthDate,
		"gender":    "vrouw", // not an AdministrativeGender code: validation fails
	}}}}

	out, warning := fc.buildResource(patientNumber, rows, map[string]string{patientNumber: "Patient"})
	if out != nil || warning == "" {
		t.Fatalf("expected the resource to fail validation, got out=%v warning=%q", out, warning)
	}
	if logs.Len() == 0 {
		t.Fatal("expected the validation failure to be logged")
	}
	for _, value := range []string{patientNumber, birthDate} {
		if strings.Contains(logs.String(), value) {
			t.Errorf("log contains patient value %q:\n%s", value, logs.String())
		}
	}
}
