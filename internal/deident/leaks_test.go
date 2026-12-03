package deident

import (
	"strings"
	"testing"

	"github.com/SanteonNL/fenix/internal/models/fhir"
)

// These tests lock in that nothing leaves de-identification unchecked or
// unchanged by accident: every way an original value could slip through
// either gets a rule or fails the whole call.

var leakTestContext = RunContext{Key: []byte("test-key"), RunID: "run-1"}

func observationRuleset(extra ...Rule) Ruleset {
	rules := []Rule{
		{Path: "Patient.id", Action: ActionHash, Algorithm: "hmac-sha256"},
		{Path: "Observation.id", Action: ActionNone, ExceptionReason: "test"},
		{Path: "Observation.status", Action: ActionNone, ExceptionReason: "test"},
		{Path: "Observation.code", Action: ActionNone, ExceptionReason: "test"},
		{Path: "**.ofType(date)", Action: ActionShift, MaxDays: intPtr(15)},
	}
	return Ruleset{Id: "test", Rule: append(rules, extra...)}
}

func observationOf(patientID string) *fhir.Observation {
	return &fhir.Observation{
		Id:      strPtr("obs-1"),
		Status:  fhir.ObservationStatusFinal,
		Code:    fhir.CodeableConcept{Text: strPtr("Body weight")},
		Subject: &fhir.Reference{Reference: strPtr("Patient/" + patientID)},
	}
}

func TestDeidentifyChecksReferenceDisplayAndIdentifier(t *testing.T) {
	obs := observationOf("patient-1")
	obs.Subject.Display = strPtr("Jan Jansen")
	obs.Subject.Identifier = &fhir.Identifier{Value: strPtr("123456782")}

	_, err := Deidentify([]Resource{{Type: "Observation", Value: obs}}, observationRuleset(), nil, leakTestContext, nil)
	if err == nil {
		t.Fatal("expected a reference's display and identifier to need a rule")
	}
	for _, path := range []string{"Observation.subject.display", "Observation.subject.identifier"} {
		if !strings.Contains(err.Error(), path) {
			t.Errorf("error should name %s, got: %v", path, err)
		}
	}
	if *obs.Subject.Reference != "Patient/patient-1" {
		t.Error("an uncovered field must leave every resource unchanged")
	}
}

func TestDeidentifyChecksNarrativeAndExtensions(t *testing.T) {
	newPatient := func() *fhir.Patient {
		return &fhir.Patient{
			Id:        strPtr("patient-1"),
			Text:      &fhir.Narrative{Div: "<div>Jan Jansen</div>"},
			Extension: []fhir.Extension{{Url: "http://example.org/ext", ValueString: strPtr("x")}},
		}
	}
	base := []Rule{{Path: "Patient.id", Action: ActionHash, Algorithm: "hmac-sha256"}}

	_, err := Deidentify([]Resource{{Type: "Patient", Value: newPatient()}}, Ruleset{Rule: base}, nil, leakTestContext, nil)
	if err == nil || !strings.Contains(err.Error(), "Patient.text") || !strings.Contains(err.Error(), "Patient.extension") {
		t.Fatalf("expected the narrative and the extension to need a rule, got: %v", err)
	}

	released := append(base,
		Rule{Path: "Patient.text", Action: ActionNone, ExceptionReason: "test"},
		Rule{Path: "Patient.extension", Action: ActionNone, ExceptionReason: "test"})
	if _, err := Deidentify([]Resource{{Type: "Patient", Value: newPatient()}}, Ruleset{Rule: released}, nil, leakTestContext, nil); err != nil {
		t.Fatalf("a none rule should release them unchanged, got: %v", err)
	}

	hashed := append(base,
		Rule{Path: "Patient.text", Action: ActionHash, Algorithm: "hmac-sha256"},
		Rule{Path: "Patient.extension", Action: ActionNone, ExceptionReason: "test"})
	if _, err := Deidentify([]Resource{{Type: "Patient", Value: newPatient()}}, Ruleset{Rule: hashed}, nil, leakTestContext, nil); err == nil {
		t.Fatal("hashing content Walk cannot enumerate must fail, not release it as it is")
	}
}

func TestDeidentifyFailsOnDateItCannotParse(t *testing.T) {
	const notFHIR = "2024-01-15 10:00:00" // a SQL timestamp, not a FHIR dateTime
	carePlan := &fhir.CarePlan{
		Id:      strPtr("cp-1"),
		Subject: fhir.Reference{Reference: strPtr("Patient/patient-1")},
		Period:  &fhir.Period{Start: strPtr(notFHIR)},
	}
	rules := Ruleset{Rule: []Rule{
		{Path: "Patient.id", Action: ActionHash, Algorithm: "hmac-sha256"},
		{Path: "CarePlan.id", Action: ActionNone, ExceptionReason: "test"},
		{Path: "CarePlan.status", Action: ActionNone, ExceptionReason: "test"},
		{Path: "CarePlan.intent", Action: ActionNone, ExceptionReason: "test"},
		{Path: "**.ofType(date)", Action: ActionShift, MaxDays: intPtr(15)},
	}}

	_, err := Deidentify([]Resource{{Type: "CarePlan", Value: carePlan}}, rules, nil, leakTestContext, nil)
	if err == nil {
		t.Fatal("a date that cannot be shifted must fail, not be released as it is")
	}
	if !strings.Contains(err.Error(), "CarePlan.period.start") {
		t.Errorf("error should name the path, got: %v", err)
	}
	if strings.Contains(err.Error(), notFHIR) {
		t.Errorf("error must not contain the value, got: %v", err)
	}
}

func TestDeidentifyFailsOnHashOfCode(t *testing.T) {
	patient := &fhir.Patient{Id: strPtr("patient-1"), Gender: genderPtr(fhir.AdministrativeGenderFemale)}
	rules := Ruleset{Rule: []Rule{
		{Path: "Patient.id", Action: ActionHash, Algorithm: "hmac-sha256"},
		{Path: "Patient.gender", Action: ActionHash, Algorithm: "hmac-sha256"},
	}}

	if _, err := Deidentify([]Resource{{Type: "Patient", Value: patient}}, rules, nil, leakTestContext, nil); err == nil {
		t.Fatal("a hash a code cannot hold must fail, not leave the original code")
	}
}

func TestDeidentifyRewritesReferenceWhateverRuleCoversIt(t *testing.T) {
	for _, action := range []string{ActionNone, ActionHash} {
		obs := observationOf("patient-1")
		rule := Rule{Path: "Observation.subject", Action: action, ExceptionReason: "test", Algorithm: "hmac-sha256"}

		if _, err := Deidentify([]Resource{{Type: "Observation", Value: obs}}, observationRuleset(rule), nil, leakTestContext, nil); err != nil {
			t.Fatalf("%s rule: %v", action, err)
		}
		want := "Patient/" + leakTestContext.Hash("patient-1")
		if *obs.Subject.Reference != want {
			t.Errorf("%s rule on the reference: got %q, want %q (Patient.id is hashed)", action, *obs.Subject.Reference, want)
		}
	}
}

func TestRestrictToDeclaredKeepsChoiceVariants(t *testing.T) {
	obs := &fhir.Observation{
		Id:            strPtr("obs-1"),
		Status:        fhir.ObservationStatusFinal,
		ValueQuantity: &fhir.Quantity{Unit: strPtr("kg")},
	}
	fields := restrictToDeclared("Observation", Walk("Observation", obs), []string{"value[x]"})
	if _, ok := fieldByPath(fields, "Observation.valueQuantity.unit"); !ok {
		t.Fatal("value[x] should keep valueQuantity")
	}
	if _, ok := fieldByPath(fields, "Observation.status"); ok {
		t.Fatal("an undeclared element should be dropped")
	}
}
