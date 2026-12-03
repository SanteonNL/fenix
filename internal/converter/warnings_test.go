// Tests for the validation warnings summary that buildResources writes.
package converter

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

// The summary holds a count per warning, no resource ids, and lands only in
// the directory set with SetWarningsDir.
func TestWriteWarningsSummary_CountsOnlyInConfiguredDir(t *testing.T) {
	warningsDirectory := t.TempDir()
	fhirConverter := NewFHIRConverter(nil, zerolog.Nop(), nil, nil)
	fhirConverter.SetWarningsDir(warningsDirectory)

	fhirConverter.writeWarningsSummary(map[string]int{"Patient validation failed: bad gender": 3})

	summary, err := os.ReadFile(filepath.Join(warningsDirectory, warningsSummaryFileName))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(summary), "3\tx: Patient validation failed: bad gender") {
		t.Errorf("summary misses the warning count:\n%s", summary)
	}
	if strings.Contains(string(summary), "ResourceIDs") {
		t.Errorf("summary lists resource ids:\n%s", summary)
	}
}

// Without a warnings directory nothing is written, not even relative to the
// working directory (which would leave output/warnings.log in the package).
func TestWriteWarningsSummary_NothingWithoutDir(t *testing.T) {
	workingDirectory := t.TempDir()
	t.Chdir(workingDirectory)
	fhirConverter := NewFHIRConverter(nil, zerolog.Nop(), nil, nil)

	fhirConverter.writeWarningsSummary(map[string]int{"Patient validation failed": 1})

	entries, err := os.ReadDir(workingDirectory)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("expected no files, found %d", len(entries))
	}
}
