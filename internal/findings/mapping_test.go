package findings

import (
	"strconv"
	"testing"
	"time"
)

func TestMappingRecordsCountEachCodePerElement(t *testing.T) {
	c := NewCollector()
	c.AddMappings("Patient", []MappingNote{{Path: "Patient.gender", Code: "M", Target: "male", Status: "mapped"}})
	c.AddMappings("Patient", []MappingNote{{Path: "Patient.gender", Code: "F", Target: "female", Status: "mapped"}})
	c.AddMappings("Patient", []MappingNote{{Path: "Patient.gender", Code: "M", Target: "male", Status: "mapped"}})
	c.AddMappings("Observation", []MappingNote{
		{Path: "Observation.code.coding.code", Code: "FCAL", Target: "38445-3", Status: "mapped"},
		{Path: "Observation.code.coding.code", Code: "XYZ", Target: "XYZ", Status: "none"},
	})
	c.AddMappings("Patient", nil) // nothing: no record, and the collector stays empty for it

	var recs []Record
	for _, r := range c.Drain("run", "src", "q", time.Time{}) {
		if r.Kind == "mapping" {
			recs = append(recs, r)
		}
	}
	if len(recs) != 2 || recs[0].Path != "Observation.code.coding.code" || recs[1].Path != "Patient.gender" {
		t.Fatalf("records, by path: %+v", recs)
	}
	g := recs[1]
	if g.RunID != "run" || g.Resource != "Patient" || g.Count != 3 || len(g.Mapped) != 2 {
		t.Fatalf("gender: %+v", g)
	}
	if g.Mapped[0] != (MappedCode{Code: "M", Target: "male", Status: "mapped", Count: 2}) || g.Mapped[1].Code != "F" {
		t.Errorf("most frequent first: %+v", g.Mapped)
	}
	if !c.Empty() {
		t.Error("Drain clears the mappings")
	}
}

func TestMappingRecordsCapTheDistinctCodes(t *testing.T) {
	c := NewCollector()
	for i := 0; i < maxMappedCodes+10; i++ {
		c.AddMappings("Observation", []MappingNote{{Path: "Observation.code.coding.code", Code: strconv.Itoa(i), Status: "none"}})
	}
	c.AddMappings("Observation", []MappingNote{{Path: "Observation.code.coding.code", Code: "0", Status: "none"}}) // a known code still counts
	r := c.Drain("run", "src", "q", time.Time{})[0]
	if len(r.Mapped) != maxMappedCodes || r.OtherValues != 10 || r.Count != maxMappedCodes+11 {
		t.Errorf("listed %d, other %d, count %d", len(r.Mapped), r.OtherValues, r.Count)
	}
	if r.Mapped[0].Code != "0" || r.Mapped[0].Count != 2 {
		t.Errorf("first: %+v", r.Mapped[0])
	}
}
