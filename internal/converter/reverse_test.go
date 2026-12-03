package converter

import (
	"reflect"
	"testing"

	"github.com/rs/zerolog"
)

// sim-observation-code.json maps MayoEndoscopicScore -> LA6751-7 for the
// Observation.code valueset; a search for the target code must find the
// source rows that hold the source code.
func TestReverseTranslate_SimObservationCode(t *testing.T) {
	svc := NewConceptMapService(zerolog.Nop())
	if err := svc.LoadJSON("../../test/data/conceptmaps/fhir/sim-observation-code.json"); err != nil {
		t.Fatal(err)
	}
	const vs = "https://decor.nictiz.nl/fhir/4.0/sansa-/ValueSet/2.16.840.1.113883.2.4.3.11.60.909.11.2--20241203090354"

	got, exact, mapped := svc.ReverseTranslate(vs, "LA6751-7")
	if !mapped || !exact || !reflect.DeepEqual(got, []string{"MayoEndoscopicScore", "LA6751-7"}) {
		t.Fatalf("got (%v, exact=%v, mapped=%v)", got, exact, mapped)
	}

	// MCD_B is mapped to the made-up DEMO_B, which the group-demo uses
	got, _, _ = svc.ReverseTranslate(vs, "DEMO_B")
	if !reflect.DeepEqual(got, []string{"MCD_B", "DEMO_B"}) {
		t.Fatalf("got %v", got)
	}

	// an unmapped source code stays as is
	got, _, _ = svc.ReverseTranslate(vs, "MCD_A")
	if !reflect.DeepEqual(got, []string{"MCD_A"}) {
		t.Fatalf("got %v", got)
	}

	// no concept map for the valueset: not mapped, code compared as is
	if _, _, mapped := svc.ReverseTranslate("http://example.org/other", "X"); mapped {
		t.Fatal("expected mapped=false")
	}
}

// ReverseTranslate must give exactly the source codes Translate maps to the
// target code, with the same precedence: a valid code or valueset member
// passes through before its mapping or the unmapped fallback is applied.
func TestReverseTranslate_FollowsTranslatePrecedence(t *testing.T) {
	const valueset = "http://example.org/ValueSet/precedence"
	service := NewConceptMapService(zerolog.Nop())
	service.byValueset[valueset] = &valuesetMap{
		entries: []translationEntry{
			{sourceCode: "VALID_SOURCE", targetCode: "TARGET"},
			{sourceCode: "OTHER_SOURCE", targetCode: "TARGET"},
		},
		validCodes: map[string]bool{"TARGET": true, "VALID_SOURCE": true},
		unmapped:   &translationEntry{targetCode: "UNKNOWN"},
	}
	service.valueSets = map[string]map[string]bool{valueset: {"MEMBER": true}}

	cases := []struct {
		targetCode string
		want       []string
	}{
		{targetCode: "MEMBER", want: []string{"MEMBER"}},
		{targetCode: "TARGET", want: []string{"OTHER_SOURCE", "TARGET"}},
	}
	for _, testCase := range cases {
		sourceCodes, _, _ := service.ReverseTranslate(valueset, testCase.targetCode)
		if !reflect.DeepEqual(sourceCodes, testCase.want) {
			t.Errorf("ReverseTranslate(%q) = %v, want %v", testCase.targetCode, sourceCodes, testCase.want)
		}
		for _, sourceCode := range sourceCodes {
			if translated, _, _, _ := service.Translate(valueset, sourceCode); translated != testCase.targetCode {
				t.Errorf("Translate(%q) = %q, but ReverseTranslate(%q) lists it", sourceCode, translated, testCase.targetCode)
			}
		}
	}
}
