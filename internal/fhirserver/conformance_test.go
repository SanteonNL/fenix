package fhirserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SanteonNL/fenix/internal/conformance"
	"github.com/rs/zerolog"
)

const testVS = `{"resourceType":"ValueSet","id":"ibd-verrichting","url":"https://ig.santeon.nl/sim-on-fhir/ValueSet/ibd-verrichting","version":"0.1.0","status":"draft",
	"compose":{"include":[{"system":"urn:oid:2.16.840.1.113883.2.4.3.27.15.5","concept":[{"code":"034407","display":"Coloscopie"},{"code":"034408"}]}]}}`

func conformanceServer(t *testing.T) *Server {
	t.Helper()
	st := conformance.NewStore(zerolog.Nop())
	for _, r := range []string{testVS,
		`{"resourceType":"StructureDefinition","id":"observation-san","url":"https://ig.santeon.nl/sim-on-fhir/StructureDefinition/observation-san","name":"ObservationSan"}`} {
		if _, err := st.Add([]byte(r), "test"); err != nil {
			t.Fatal(err)
		}
	}
	return &Server{conformance: st, log: zerolog.Nop()}
}

func get(t *testing.T, s *Server, path string) (int, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	s.handleSearch(rec, httptest.NewRequest(http.MethodGet, path, nil))
	var body map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &body)
	return rec.Code, body
}

func TestConformanceEndpoints(t *testing.T) {
	s := conformanceServer(t)

	code, body := get(t, s, "/r4/StructureDefinition?url=https://ig.santeon.nl/sim-on-fhir/StructureDefinition/observation-san")
	if code != 200 || body["total"].(float64) != 1 {
		t.Fatalf("search by url: %d %v", code, body)
	}
	code, body = get(t, s, "/r4/ValueSet/ibd-verrichting")
	if code != 200 || body["url"] != "https://ig.santeon.nl/sim-on-fhir/ValueSet/ibd-verrichting" {
		t.Fatalf("read: %d %v", code, body)
	}
	if code, _ = get(t, s, "/r4/ValueSet/missing"); code != 404 {
		t.Fatalf("read missing: %d", code)
	}

	code, body = get(t, s, "/r4/ValueSet/$expand?url=https://ig.santeon.nl/sim-on-fhir/ValueSet/ibd-verrichting&count=1")
	if code != 200 {
		t.Fatalf("expand: %d %v", code, body)
	}
	exp := body["expansion"].(map[string]any)
	if exp["total"].(float64) != 2 || len(exp["contains"].([]any)) != 1 {
		t.Fatalf("expand paging: %v", exp)
	}

	code, body = get(t, s, "/r4/ValueSet/ibd-verrichting/$validate-code?system=urn:oid:2.16.840.1.113883.2.4.3.27.15.5&code=034407")
	if code != 200 || !strings.Contains(mustJSON(body), `"valueBoolean":true`) || !strings.Contains(mustJSON(body), "Coloscopie") {
		t.Fatalf("validate-code: %d %v", code, body)
	}
	_, body = get(t, s, "/r4/ValueSet/$validate-code?url=https://ig.santeon.nl/sim-on-fhir/ValueSet/ibd-verrichting&system=http://loinc.org&code=034407")
	if !strings.Contains(mustJSON(body), `"valueBoolean":false`) {
		t.Fatalf("validate-code wrong system should be false: %v", body)
	}
	if code, _ = get(t, s, "/r4/ValueSet/$expand?url=https://ex.org/unknown"); code != 404 {
		t.Fatalf("expand unknown: %d", code)
	}
	if code, _ = get(t, s, "/r4/ValueSet?publisher=x"); code != 400 {
		t.Fatalf("unsupported search param: %d", code)
	}
}

func TestInModifier(t *testing.T) {
	s := conformanceServer(t)
	lookup := func(rt, code string) (string, string, bool) {
		if code == "code" {
			return "code", "token", true
		}
		return "", "", false
	}
	proc := func(system, code string) interface{} {
		return map[string]interface{}{"resourceType": "Procedure",
			"code": map[string]interface{}{"coding": []interface{}{map[string]interface{}{"system": system, "code": code}}}}
	}
	nza := "urn:oid:2.16.840.1.113883.2.4.3.27.15.5"
	resources := []interface{}{proc(nza, "034407"), proc(nza, "999999"), proc("http://snomed.info/sct", "034408"),
		map[string]interface{}{"resourceType": "Procedure"}}
	vs := "https://ig.santeon.nl/sim-on-fhir/ValueSet/ibd-verrichting"

	in := filterUnwiredParams("Procedure", map[string]string{"code:in": vs}, nil, resources, lookup, s.filterDeps())
	if len(in) != 1 {
		t.Fatalf(":in should keep only the member coding, got %d", len(in))
	}
	notIn := filterUnwiredParams("Procedure", map[string]string{"code:not-in": vs}, nil, resources, lookup, s.filterDeps())
	if len(notIn) != 3 {
		t.Fatalf(":not-in should keep the other three (also the one without code), got %d", len(notIn))
	}
	if err := s.checkValueSetParams(map[string]string{"code:in": "https://ex.org/unknown"}); err == nil {
		t.Fatal("an unknown ValueSet must be refused up front")
	}
	if err := s.checkValueSetParams(map[string]string{"code:in": vs}); err != nil {
		t.Fatal(err)
	}
	if err := (&Server{}).checkValueSetParams(map[string]string{"code:in": vs}); err == nil {
		t.Fatal(":in without any ValueSets loaded must be refused")
	}
}

func TestTokenOrAndEscapes(t *testing.T) {
	field := map[string]interface{}{"coding": []interface{}{map[string]interface{}{"system": "https://s", "code": "0313|922"}}}
	if !matchToken(field, `https://s|0313\|922`) {
		t.Fatal("escaped | inside the code")
	}
	if !matchToken(field, `https://x|1,https://s|0313\|922`) {
		t.Fatal("comma is OR")
	}
	if matchToken(field, `https://s|0313`) {
		t.Fatal("partial code must not match")
	}
	if !matchToken("final", "amended,final") {
		t.Fatal("OR on a plain code")
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestCodeSystemOperations(t *testing.T) {
	st := conformance.NewStore(zerolog.Nop())
	cs := `{"resourceType":"CodeSystem","id":"nza-zorgtype","url":"https://declaratie.nza.nl/zorgtype","version":"20250501",
		"name":"NzaZorgtype","content":"complete","concept":[
		{"code":"11","display":"Reguliere zorg","designation":[{"use":{"display":"eerdere NZa-omschrijving"},"value":"reguliere zorg"}],
		 "property":[{"code":"effectiveDate","valueDateTime":"2002-04-01"},{"code":"status","valueCode":"active"}]},
		{"code":"12","display":"Spoedeisende zorg",
		 "property":[{"code":"retirementDate","valueDateTime":"2007-12-31"},{"code":"status","valueCode":"retired"}]}]}`
	if _, err := st.Add([]byte(cs), "test"); err != nil {
		t.Fatal(err)
	}
	s := &Server{conformance: st, log: zerolog.Nop()}
	param := func(body map[string]any, name string) any {
		for _, p := range body["parameter"].([]any) {
			if m := p.(map[string]any); m["name"] == name {
				for k, v := range m {
					if k != "name" {
						return v
					}
				}
			}
		}
		return nil
	}

	code, body := get(t, s, "/r4/CodeSystem/$lookup?system=https://declaratie.nza.nl/zorgtype&code=11")
	if code != 200 || param(body, "display") != "Reguliere zorg" || param(body, "version") != "20250501" {
		t.Fatalf("$lookup: %d %s", code, mustJSON(body))
	}
	if !strings.Contains(mustJSON(body), `"valueDateTime":"2002-04-01"`) || !strings.Contains(mustJSON(body), `"valueString":"reguliere zorg"`) {
		t.Fatalf("$lookup should give properties and designations: %s", mustJSON(body))
	}
	if code, _ := get(t, s, "/r4/CodeSystem/$lookup?system=https://declaratie.nza.nl/zorgtype&code=99"); code != 404 {
		t.Fatalf("$lookup of an unknown code: %d", code)
	}
	if code, _ := get(t, s, "/r4/CodeSystem/$lookup?system=https://ex.org/other&code=1"); code != 404 {
		t.Fatalf("$lookup in an unknown code system: %d", code)
	}

	_, body = get(t, s, "/r4/CodeSystem/nza-zorgtype/$validate-code?code=12")
	if param(body, "result") != true || !strings.Contains(param(body, "message").(string), "retired since 2007-12-31") {
		t.Fatalf("a retired code exists, with a message: %s", mustJSON(body))
	}
	_, body = get(t, s, "/r4/CodeSystem/$validate-code?url=https://declaratie.nza.nl/zorgtype&code=11&display=reguliere%20zorg")
	if param(body, "result") != true || param(body, "message") == nil {
		t.Fatalf("an older description is valid, with a message: %s", mustJSON(body))
	}
	_, body = get(t, s, "/r4/CodeSystem/$validate-code?url=https://declaratie.nza.nl/zorgtype&code=11&display=iets%20anders")
	if param(body, "result") != false {
		t.Fatalf("a wrong display is invalid: %s", mustJSON(body))
	}
	_, body = get(t, s, "/r4/CodeSystem/$validate-code?url=https://declaratie.nza.nl/zorgtype&code=99")
	if param(body, "result") != false {
		t.Fatalf("an unknown code is invalid: %s", mustJSON(body))
	}
	if code, _ := get(t, s, "/r4/CodeSystem/$subsumes?system=https://declaratie.nza.nl/zorgtype&codeA=11&codeB=12"); code != 404 {
		t.Fatalf("other operations are refused: %d", code)
	}
}

func TestTerminologyBrowserAPI(t *testing.T) {
	s := conformanceServer(t)
	cs := `{"resourceType":"CodeSystem","id":"nza-zorgtype","url":"https://declaratie.nza.nl/zorgtype","version":"20250501","name":"NzaZorgtype","content":"complete","concept":[{"code":"11"}]}`
	if _, err := s.conformance.Add([]byte(cs), "queries/nza/conformance/codesystem.sql"); err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	call := func(path string) (int, []byte) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		return rec.Code, rec.Body.Bytes()
	}

	code, body := call("/terminology")
	if code != 200 || !strings.Contains(string(body), "FENIX Terminology") {
		t.Fatalf("page: %d", code)
	}
	code, body = call("/api/terminology")
	var list struct{ Items []terminologyItem }
	if code != 200 || json.Unmarshal(body, &list) != nil {
		t.Fatalf("list: %d %s", code, body)
	}
	var sawCS, sawVS bool
	for _, it := range list.Items {
		if it.Type == "CodeSystem" && it.ID == "nza-zorgtype" && it.Origin == "source nza" {
			sawCS = true
		}
		if it.Type == "ValueSet" && it.ID == "ibd-verrichting" {
			sawVS = true
		}
		if it.Type == "StructureDefinition" {
			t.Fatal("only CodeSystems and ValueSets are listed")
		}
	}
	if !sawCS || !sawVS {
		t.Fatalf("list should hold the CodeSystem (origin source nza) and the ValueSet: %s", body)
	}

	code, body = call("/api/terminology/resource?type=CodeSystem&url=https://declaratie.nza.nl/zorgtype&version=20250501")
	if code != 200 || !strings.Contains(string(body), `"code":"11"`) {
		t.Fatalf("resource by url: %d %s", code, body)
	}
	if code, _ = call("/api/terminology/resource?type=ValueSet&id=ibd-verrichting"); code != 200 {
		t.Fatalf("resource by id: %d", code)
	}
	if code, _ = call("/api/terminology/resource?type=CodeSystem&url=https://ex.org/none"); code != 404 {
		t.Fatalf("unknown: %d", code)
	}
	if code, _ = call("/api/terminology/resource?type=StructureDefinition&id=observation-san"); code != 400 {
		t.Fatalf("other types are refused: %d", code)
	}
	if code, _ = call("/api/terminology"); code != 200 {
		t.Fatal(code)
	}
	if code, _ := (&Server{}).handlerCode("/api/terminology"); code != 404 {
		t.Fatalf("without a store: %d", code)
	}
}

func (s *Server) handlerCode(path string) (int, []byte) {
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec.Code, rec.Body.Bytes()
}
