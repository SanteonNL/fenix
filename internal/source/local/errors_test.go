package local

import (
	"errors"
	"strings"
	"testing"
)

// The caller logs a RowLoadError, so it must never carry a row's key value
// (often a patient number).
func TestRowLoadErrorHoldsNoKeyValues(t *testing.T) {
	rowErr := &RowLoadError{Table: "sim_patient"}
	rowErr.addDuplicate("Identificatienummer")
	rowErr.addDuplicate("Identificatienummer")
	rowErr.addFailure(errors.New("NOT NULL constraint failed: sim_patient.GeslachtCode"))

	got := rowErr.Error()
	want := "table sim_patient: 1 row(s) failed (first: NOT NULL constraint failed: sim_patient.GeslachtCode); 2 row(s) skipped with a duplicate Identificatienummer"
	if got != want {
		t.Errorf("Error()\n got  %q\n want %q", got, want)
	}
	if strings.Contains(got, "P0") {
		t.Errorf("error must not contain key values: %q", got)
	}
}
