package querycompiler

import "testing"

// A search value is rendered between single quotes in the SQL templates, so
// a quote in it must not end the literal.
func TestBuildTemplateVarsEscapesQuotes(t *testing.T) {
	idx := searchParamIndex{
		"Patient": {
			"gender":    {expression: "Patient.gender", paramType: "string"},
			"birthdate": {expression: "Patient.birthDate", paramType: "date"},
		},
		"Observation": {
			"code": {expression: "Observation.code", paramType: "token"},
		},
	}

	vars := buildTemplateVars("Patient", map[string]string{
		"gender":    "x' OR '1'='1",
		"birthdate": "ge2020-01-01' OR '1'='1",
	}, []string{"gender", "birthdate"}, idx, nil)
	if got, want := vars["gender"], "x'' OR ''1''=''1"; got != want {
		t.Errorf("gender = %q, want %q", got, want)
	}
	if got, want := vars["birthDate_from"], "2020-01-01'' OR ''1''=''1"; got != want {
		t.Errorf("birthDate_from = %q, want %q", got, want)
	}

	vars = buildTemplateVars("Observation", map[string]string{"code": "sys'tem|c'ode"}, []string{"code"}, idx, nil)
	if got, want := vars["code_system"], "sys''tem"; got != want {
		t.Errorf("code_system = %q, want %q", got, want)
	}
	if got, want := vars["code_in"], "'c''ode'"; got != want {
		t.Errorf("code_in = %q, want %q", got, want)
	}
}
