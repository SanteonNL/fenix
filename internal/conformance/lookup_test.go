package conformance

import "testing"

const (
	nzaFragment = `{"resourceType":"CodeSystem","id":"nza-zorgtype","url":"https://declaratie.nza.nl/zorgtype","version":"20250501",
		"content":"fragment","concept":[{"code":"11","display":"Reguliere zorg"}]}`
	nzaComplete = `{"resourceType":"CodeSystem","id":"nza-zorgtype","url":"https://declaratie.nza.nl/zorgtype","version":"20250501",
		"name":"NzaZorgtype","content":"complete","concept":[
		{"code":"11","display":"Reguliere zorg","designation":[{"use":{"display":"eerdere NZa-omschrijving"},"value":"reguliere zorg"}],
		 "property":[{"code":"effectiveDate","valueDateTime":"2002-04-01"},{"code":"status","valueCode":"active"}]},
		{"code":"12","display":"Spoedeisende zorg",
		 "property":[{"code":"effectiveDate","valueDateTime":"2002-04-01"},{"code":"retirementDate","valueDateTime":"2007-12-31"},{"code":"status","valueCode":"retired"}]}]}`
	vsAllZorgtype = `{"resourceType":"ValueSet","id":"zorgtypen","url":"https://ex.org/ValueSet/zorgtypen",
		"compose":{"include":[{"system":"https://declaratie.nza.nl/zorgtype"}]}}`
)

// A complete CodeSystem replaces the fragment of the same url and version (whichever comes first
// in loading order); the reverse, or a second fragment, is a duplicate as before.
func TestCompleteReplacesFragment(t *testing.T) {
	s := newTestStore(t, nzaFragment, vsAllZorgtype)
	if _, err := s.Expand("https://ex.org/ValueSet/zorgtypen"); err == nil {
		t.Fatal("a fragment cannot be expanded as a whole code system")
	}
	if ok, err := s.Add([]byte(nzaComplete), "source nza"); err != nil || !ok {
		t.Fatalf("complete should replace the fragment: ok=%v err=%v", ok, err)
	}
	if e, ok := s.Read("CodeSystem", "nza-zorgtype"); !ok || e.Origin != "source nza" {
		t.Fatalf("read by id should give the complete one, got %+v", e)
	}
	if n := s.Count()["CodeSystem"]; n != 1 {
		t.Fatalf("the fragment should be gone, %d CodeSystems", n)
	}
	x, err := s.Expand("https://ex.org/ValueSet/zorgtypen")
	if err != nil || len(x.Concepts) != 2 {
		t.Fatalf("the earlier failed expansion must not stick: %v %+v", err, x)
	}
	if ok, _ := s.Add([]byte(nzaFragment), "package"); ok {
		t.Fatal("a fragment must not replace the complete CodeSystem")
	}
}

func TestLookupCode(t *testing.T) {
	s := newTestStore(t, nzaComplete)
	c, found, err := s.LookupCode("https://declaratie.nza.nl/zorgtype", "12")
	if err != nil || !found {
		t.Fatalf("12: found=%v err=%v", found, err)
	}
	if c.Display != "Spoedeisende zorg" || !c.Retired() || c.Property("retirementDate") != "2007-12-31" || c.Name != "NzaZorgtype" {
		t.Fatalf("12: %+v", c)
	}
	c, found, _ = s.LookupCode("CodeSystem/nza-zorgtype", "11")
	if !found || c.Retired() || len(c.Designations) != 1 || c.Designations[0].Value != "reguliere zorg" {
		t.Fatalf("11: %+v", c)
	}
	if _, found, err = s.LookupCode("https://declaratie.nza.nl/zorgtype|20250501", "99"); found || err != nil {
		t.Fatalf("99 does not exist: found=%v err=%v", found, err)
	}
	if _, _, err = s.LookupCode("https://declaratie.nza.nl/zorgtype|1999", "11"); err == nil {
		t.Fatal("an unknown version is not loaded")
	}

	f := newTestStore(t, nzaFragment)
	c, found, _ = f.LookupCode("https://declaratie.nza.nl/zorgtype", "12")
	if found || c.Content != "fragment" {
		t.Fatalf("not in a fragment says so: %+v", c)
	}
}
