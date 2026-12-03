package conformance

import (
	"strings"
	"testing"
)

func hipsLines(t *testing.T, f HipsFile) []string {
	t.Helper()
	return strings.Split(strings.TrimSuffix(string(f.Data), "\r\n"), "\r\n")
}

func TestHipsCSVCodeSystem(t *testing.T) {
	cs := `{"resourceType":"CodeSystem","id":"cibg-addon-indicatie","url":"http://farmatec.nl","version":"2026-12",
		"name":"CibgAddonIndicatie","status":"active","content":"complete","count":2,"date":"2026-11-18",
		"identifier":[{"system":"urn:ietf:rfc:3986","value":"urn:oid:1.2.3"}],
		"concept":[
			{"code":"54","display":"RCC; Adv  (Volw.)","definition":"Niercel-\nkanker.",
			 "designation":[{"language":"nl-NL","use":{"display":"eerdere CIBG-omschrijving"},"value":"RCC (Volw.)"},
			                {"language":"nl-NL","use":{"display":"eerdere CIBG-omschrijving"},"value":"RCC"}],
			 "property":[{"code":"status","valueCode":"active"}],
			 "concept":[{"code":"54.1","display":"Kind","property":[{"code":"ordinalValue","valueDecimal":2.5}]}]}
		]}`
	files, err := HipsCSV([]byte(cs))
	if err != nil || len(files) != 2 {
		t.Fatalf("want 2 files: %v %v", files, err)
	}
	vs, csv := files[0], files[1]
	if vs.Path != "valuesets/valueset_CibgAddonIndicatie.csv" || csv.Path != "codesystems/CibgAddonIndicatie.csv" {
		t.Fatalf("paths: %s %s", vs.Path, csv.Path)
	}
	want := []string{
		"valueset_name;system;code;display;definition;ordinalValue;version;conceptOrder",
		`CibgAddonIndicatie;http://farmatec.nl;54;"RCC; Adv (Volw.)";Niercel- kanker.;;2026-12;1`,
		"CibgAddonIndicatie;http://farmatec.nl;54.1;Kind;;2.5;2026-12;2",
	}
	if got := hipsLines(t, vs); strings.Join(got, "\n") != strings.Join(want, "\n") || vs.Rows != 2 {
		t.Fatalf("valueset:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	got := hipsLines(t, csv)
	if got[0] != strings.Join(HipsCodeSystemHeader, ";") || len(got) != 4 || csv.Rows != 3 {
		t.Fatalf("codesystem: one row per designation, a row for the concept without one:\n%s", strings.Join(got, "\n"))
	}
	head := "cibg-addon-indicatie;http://farmatec.nl;urn:ietf:rfc:3986;urn:oid:1.2.3;2026-12;CibgAddonIndicatie;active;complete;2;2026-11-18;"
	if got[1] != head+`54;"RCC; Adv (Volw.)";Niercel- kanker.;active;nl-NL;;;eerdere CIBG-omschrijving;RCC (Volw.)` ||
		got[2] != head+`54;"RCC; Adv (Volw.)";Niercel- kanker.;active;nl-NL;;;eerdere CIBG-omschrijving;RCC` ||
		got[3] != head+"54.1;Kind;;;;;;;" {
		t.Fatalf("codesystem rows:\n%s", strings.Join(got[1:], "\n"))
	}
}

func TestHipsCSVValueSet(t *testing.T) {
	compose := `{"resourceType":"ValueSet","id":"vs","name":"ZorgTypeCode","version":"1",
		"compose":{"include":[
			{"system":"https://declaratie.nza.nl/zorgtype","concept":[
				{"code":"11","display":"Reguliere zorg","extension":[{"url":"http://x/StructureDefinition/ordinalValue","valueDecimal":1}]},
				{"code":"21","display":"Vervolg"}]},
			{"system":"http://terminology.hl7.org/CodeSystem/v3-NullFlavor","version":"2.0","concept":[{"code":"OTH","display":"Other"}]}]}}`
	files, err := HipsCSV([]byte(compose))
	if err != nil || len(files) != 1 || files[0].Path != "valuesets/valueset_ZorgTypeCode.csv" {
		t.Fatalf("want one valueset file: %v %v", files, err)
	}
	want := []string{
		"valueset_name;system;code;display;definition;ordinalValue;version;conceptOrder",
		"ZorgTypeCode;https://declaratie.nza.nl/zorgtype;11;Reguliere zorg;;1;1;1",
		"ZorgTypeCode;https://declaratie.nza.nl/zorgtype;21;Vervolg;;;1;2",
		"ZorgTypeCode;http://terminology.hl7.org/CodeSystem/v3-NullFlavor;OTH;Other;;;2.0;3",
	}
	if got := hipsLines(t, files[0]); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("compose:\n%s", strings.Join(got, "\n"))
	}

	// No concepts in compose: the expansion is used (nested items flattened).
	expanded := `{"resourceType":"ValueSet","id":"vs-exp","compose":{"include":[{"system":"http://a"}]},
		"expansion":{"contains":[{"system":"http://a","code":"x","display":"X","contains":[{"system":"http://a","code":"y","display":"Y"}]}]}}`
	files, err = HipsCSV([]byte(expanded))
	if err != nil || len(files) != 1 || files[0].Rows != 2 || files[0].Path != "valuesets/valueset_vs-exp.csv" {
		t.Fatalf("expansion: %v %v", files, err)
	}

	// Neither: an error.
	if _, err := HipsCSV([]byte(`{"resourceType":"ValueSet","id":"leeg","compose":{"include":[{"system":"http://a"}]}}`)); err == nil {
		t.Fatal("a ValueSet without concepts or expansion must fail")
	}
	// Another resource type: nothing.
	if files, err := HipsCSV([]byte(`{"resourceType":"ConceptMap","id":"m"}`)); err != nil || files != nil {
		t.Fatalf("ConceptMap: %v %v", files, err)
	}
}
