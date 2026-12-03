// Tests that a collector with CountsOnly set, as with de-identification on,
// writes no resource ids, values or resources into the findings.
package findings

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestCountsOnlyKeepsNoIdsValuesOrResources(t *testing.T) {
	collector := NewCollector()
	collector.IncludeResources = true
	collector.CountsOnly = true

	if collector.NeedsSample(CodeDataValue, "Patient", "", "Patient.gender", "invalid code") {
		t.Error("NeedsSample must be false with CountsOnly set")
	}
	for index := 0; index < 4; index++ {
		identifier := fmt.Sprintf("secret-id-%d", index)
		collector.AddSample(Error, CodeDataValue, "Patient", "", "Patient.gender", "invalid code", identifier, "secret-value", []byte(`{"id":"`+identifier+`"}`))
	}
	collector.ResourceDone("Patient", false)
	collector.Clean("Patient", "secret-clean-id", func() []byte { return []byte(`{"id":"secret-clean-id"}`) })

	profileTally := NewProfileTally()
	for index := 0; index < 20; index++ {
		profileTally.Row("Observation")
		profileTally.Cell("Observation", "Observation.status", "secret-status", true)
		profileTally.Cell("Observation", "Observation.valueQuantity.value", fmt.Sprintf("%d.5", index), true)
	}
	collector.Profile = true
	collector.MergeProfile(profileTally)
	collector.AddMappings("Patient", []MappingNote{{Path: "Patient.gender", Code: "secret-code", Target: "male", Status: "mapped"}})

	records := collector.Drain("run", "source", "query", time.Time{})
	recordsByKind := map[string]int{}
	for _, record := range records {
		recordsByKind[record.Kind]++
		if len(record.Examples) != 0 || len(record.Samples) != 0 || len(record.Values) != 0 ||
			record.OtherValues != 0 || record.Min != "" || record.Max != "" || len(record.Mapped) != 0 {
			t.Errorf("%s record %s keeps data: %+v", record.Kind, record.Path, record)
		}
		if record.Kind == "finding" && record.Count != 4 {
			t.Errorf("finding count = %d, want 4", record.Count)
		}
		if record.Kind == "summary" && (record.Seen != 1 || record.Clean == nil || *record.Clean != 1) {
			t.Errorf("summary counts = %+v", record)
		}
	}
	for _, kind := range []string{"finding", "summary", "profile", "mapping"} {
		if recordsByKind[kind] == 0 {
			t.Errorf("no %s record: counts and paths must stay", kind)
		}
	}
	serialised, err := json.Marshal(records)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(serialised), "secret") {
		t.Errorf("findings contain data: %s", serialised)
	}
}
