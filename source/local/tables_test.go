// Tests for BuildTables: checking a `tables` block and building the tables of a source,
// and for loading only the files that are listed. All names and data are synthetic.
package local

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SanteonNL/fenix/source"
	"github.com/rs/zerolog"
)

func TestBuildTablesAttachesListTablesToTheTableBeforeTheDot(t *testing.T) {
	tables, err := BuildTables([]source.TableSpec{
		{Name: "pja_journeys.steps.completions"},
		{Name: "pja_journeys", File: "journeys.json", PrimaryKey: "id"},
		{Name: "pja_journeys.steps", PrimaryKey: "step_nr"},
		{Name: "pja_treatments", File: "treatments.csv", Delimiter: ";"},
	}, FromFile)
	if err != nil {
		t.Fatal(err)
	}
	if len(tables) != 2 {
		t.Fatalf("tables = %+v, want pja_journeys and pja_treatments", tables)
	}

	journeys, treatments := tables[0], tables[1]
	steps := journeys.Config.ListTables["steps"]
	if journeys.Name != "pja_journeys" || journeys.Config.PrimaryKeyField != "id" || steps == nil {
		t.Fatalf("pja_journeys: unexpected %+v", journeys)
	}
	if steps.PrimaryKeyField != "step_nr" || steps.ListTables["completions"] == nil {
		t.Errorf("pja_journeys.steps: unexpected %+v", steps)
	}
	if treatments.Delimiter != ';' || journeys.Delimiter != 0 {
		t.Errorf("delimiters = %q and %q, want ';' for the CSV and none for the JSON file", treatments.Delimiter, journeys.Delimiter)
	}
}

func TestBuildTablesExplainsWhatToChange(t *testing.T) {
	testCases := map[string]struct {
		specs         []source.TableSpec
		origin        DataOrigin
		expectedError string
	}{
		"no tables": {
			specs:         nil,
			expectedError: "list every table to load under tables",
		},
		"file missing": {
			specs:         []source.TableSpec{{Name: "pja_journeys"}},
			expectedError: "tables.pja_journeys: file is missing",
		},
		"endpoint in a file source": {
			specs:         []source.TableSpec{{Name: "pja_journeys", Endpoint: "/v1/journeys"}},
			expectedError: "endpoint is only for a source of type api",
		},
		"unknown file format": {
			specs:         []source.TableSpec{{Name: "pja_journeys", File: "journeys.xml"}},
			expectedError: "only .csv and .json files can be read",
		},
		"CSV file without delimiter": {
			specs:         []source.TableSpec{{Name: "pja_treatments", File: "treatments.csv"}},
			expectedError: `delimiter is missing: the character between the columns of treatments.csv, usually ";"`,
		},
		"delimiter for a JSON file": {
			specs:         []source.TableSpec{{Name: "pja_journeys", File: "journeys.json", Delimiter: ";"}},
			expectedError: "delimiter only applies to a .csv file",
		},
		"one file in two tables": {
			specs: []source.TableSpec{
				{Name: "pja_journeys", File: "journeys.json"},
				{Name: "pja_journeys_copy", File: "journeys.json"},
			},
			expectedError: "file journeys.json already fills table pja_journeys; one file fills one table",
		},
		"list table with its own file": {
			specs: []source.TableSpec{
				{Name: "pja_journeys", File: "journeys.json", PrimaryKey: "id"},
				{Name: "pja_journeys.steps", File: "steps.json"},
			},
			expectedError: "gets its data from there; remove file",
		},
		"table before the dot not listed": {
			specs:         []source.TableSpec{{Name: "pja_journeys.steps"}},
			expectedError: "tables.pja_journeys.steps: also list pja_journeys, with a primary_key",
		},
		"table before the dot without primary key": {
			specs: []source.TableSpec{
				{Name: "pja_journeys", File: "journeys.json"},
				{Name: "pja_journeys.steps"},
			},
			expectedError: "pja_journeys needs a primary_key",
		},
		"list in a CSV file": {
			specs: []source.TableSpec{
				{Name: "pja_treatments", File: "treatments.csv", Delimiter: ";", PrimaryKey: "id"},
				{Name: "pja_treatments.attributes"},
			},
			expectedError: "a CSV file has no lists",
		},
		"same name in other case": {
			specs: []source.TableSpec{
				{Name: "pja_journeys", File: "journeys.json"},
				{Name: "PJA_journeys", File: "journeys_old.json"},
			},
			expectedError: "listed twice",
		},
		"file in an api source": {
			specs:         []source.TableSpec{{Name: "luscii_alerts", File: "alerts.json"}},
			origin:        FromEndpoint,
			expectedError: "give the endpoint that fills this table instead",
		},
	}
	for name, testCase := range testCases {
		t.Run(name, func(t *testing.T) {
			_, err := BuildTables(testCase.specs, testCase.origin)
			if err == nil || !strings.Contains(err.Error(), testCase.expectedError) {
				t.Fatalf("want error containing %q, got %v", testCase.expectedError, err)
			}
		})
	}
}

func TestLocalFilesLoadsOnlyListedFilesAndGivesCSVAKey(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "journeys.json", `[{"id": 101, "steps": [{"step_nr": 1}]}]`)
	writeTestFile(t, dir, "treatments.csv", "id;name\n7;Heup\n8;Knie\n")
	writeTestFile(t, dir, "export_oud.json", `[{"id": 1}]`)

	tables, err := BuildTables([]source.TableSpec{
		{Name: "pja_journeys", File: "journeys.json", PrimaryKey: "id"},
		{Name: "pja_journeys.steps", PrimaryKey: "step_nr"},
		{Name: "pja_treatments", File: "treatments.csv", Delimiter: ";", PrimaryKey: "id"},
	}, FromFile)
	if err != nil {
		t.Fatal(err)
	}
	database := openTestDatabase(t)
	var logOutput bytes.Buffer
	if err := New("pja", dir, tables, zerolog.New(&logOutput)).Load(context.Background(), database); err != nil {
		t.Fatal(err)
	}

	checks := map[string]int{
		`SELECT COUNT(*) FROM "pja_journeys"`:                               1,
		`SELECT COUNT(*) FROM "pja_journeys_steps"`:                         1,
		`SELECT COUNT(*) FROM "pja_treatments" WHERE "name" = 'Knie'`:       1,
		`SELECT COUNT(*) FROM sqlite_master WHERE name LIKE '%export_oud%'`: 0,
	}
	for query, expectedCount := range checks {
		if actualCount := countRows(t, database, query); actualCount != expectedCount {
			t.Errorf("%s = %d, want %d", query, actualCount, expectedCount)
		}
	}
	if !strings.Contains(logOutput.String(), "export_oud.json") || !strings.Contains(logOutput.String(), "is not in tables and is not loaded") {
		t.Errorf("log does not report the unlisted file:\n%s", logOutput.String())
	}

	// The CSV table has a primary key now: a duplicate id is refused.
	_, err = database.Exec(`INSERT INTO "pja_treatments" ("id", "name") VALUES ('7', 'Schouder')`)
	if err == nil {
		t.Error("insert of a second id 7 into pja_treatments succeeded, want a primary key violation")
	}
}

func TestPartialDeliveryEndsWithOverviewPerTable(t *testing.T) {
	// The delivery holds only Contact.csv; patient.csv is listed in tables but not delivered.
	dir := t.TempDir()
	writeTestFile(t, dir, "Contact.csv", "contact_id;datum\nc1;2025-01-05\nc2;2025-02-10\n")
	tables, err := BuildTables([]source.TableSpec{
		{Name: "sim_contact", File: "Contact.csv", Delimiter: ";"},
		{Name: "sim_patient", File: "patient.csv", Delimiter: ";"},
	}, FromFile)
	if err != nil {
		t.Fatal(err)
	}
	var logOutput bytes.Buffer
	if err := New("sim", dir, tables, zerolog.New(&logOutput)).Load(context.Background(), openTestDatabase(t)); err != nil {
		t.Fatal(err)
	}

	for _, expected := range []string{
		"file not delivered, table not loaded",
		"overview: sim_contact: loaded, 2 rows; sim_patient: not delivered (patient.csv)",
	} {
		if !strings.Contains(logOutput.String(), expected) {
			t.Errorf("log does not contain %q:\n%s", expected, logOutput.String())
		}
	}
	if strings.Contains(logOutput.String(), "load failed") {
		t.Errorf("a file that is not delivered is reported as a failure:\n%s", logOutput.String())
	}
}

func TestCSVSourceWritesNoJSONFile(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, dir, "journeys.json", `[{"id": 101}]`)
	writeTestFile(t, dir, "treatments.csv", "id;name\n7;Heup\n")
	tables, err := BuildTables([]source.TableSpec{
		{Name: "pja_journeys", File: "journeys.json", PrimaryKey: "id"},
		{Name: "pja_treatments", File: "treatments.csv", Delimiter: ";"},
	}, FromFile)
	if err != nil {
		t.Fatal(err)
	}

	fileWriter := &recordingFileWriter{}
	localSource := New("pja", dir, tables, zerolog.Nop())
	localSource.SetFileWriter(fileWriter)
	if err := localSource.Load(context.Background(), openTestDatabase(t)); err != nil {
		t.Fatal(err)
	}

	// A CSV goes 1-to-1 into staging: only a CSV file. A JSON source also gets its JSON file.
	if strings.Join(fileWriter.csvTables, ",") != "pja_journeys,pja_treatments" {
		t.Errorf("CSV files written for %v, want pja_journeys and pja_treatments", fileWriter.csvTables)
	}
	if strings.Join(fileWriter.jsonTables, ",") != "pja_journeys" {
		t.Errorf("JSON files written for %v, want only pja_journeys", fileWriter.jsonTables)
	}
}

// recordingFileWriter remembers for which tables a CSV or JSON file was written.
type recordingFileWriter struct {
	csvTables, jsonTables []string
}

func (writer *recordingFileWriter) WriteTableFull(table string, _ []string, _ []map[string]any) error {
	writer.csvTables = append(writer.csvTables, table)
	return nil
}

func (writer *recordingFileWriter) WriteTableAppend(table string, _ []string, _ []map[string]any) error {
	writer.csvTables = append(writer.csvTables, table)
	return nil
}

func (writer *recordingFileWriter) WriteJSONFull(name string, _ []map[string]any) error {
	writer.jsonTables = append(writer.jsonTables, name)
	return nil
}

func (writer *recordingFileWriter) UpsertJSON(name string, _ string, _ []map[string]any) error {
	writer.jsonTables = append(writer.jsonTables, name)
	return nil
}

// writeTestFile writes a file with the given content into dir.
func writeTestFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
