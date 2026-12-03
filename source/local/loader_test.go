// Tests for json_options parsing and for primary-key handling in the Loader: linking list
// tables to the tables above them, keys that are unique only within their parent (step 1 in
// every journey), and refusing to load tables with missing or duplicate keys.
//
// All data is synthetic. The journey example is the one in docs/branch_wijzigingen.md:
// two journeys that both have a step 1 and a step 2.
package local

import (
	"bytes"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/jmoiron/sqlx"
	"github.com/rs/zerolog"
	"gopkg.in/yaml.v3"
	_ "modernc.org/sqlite"
)

func TestParseJSONOptionsRejectsOldOptionNames(t *testing.T) {
	testCases := map[string]struct {
		options      map[string]any
		expectedHint string
	}{
		"id_field": {
			options:      map[string]any{"id_field": "id"},
			expectedHint: "renamed to primary_key_field",
		},
		"children": {
			options:      map[string]any{"primary_key_field": "id", "children": map[string]any{"steps": nil}},
			expectedHint: "list each table as its own entry, for example journeys.steps",
		},
	}
	for name, testCase := range testCases {
		t.Run(name, func(t *testing.T) {
			_, err := ParseJSONOptions(map[string]any{"json_options": map[string]any{"journeys": testCase.options}})
			if err == nil || !strings.Contains(err.Error(), testCase.expectedHint) {
				t.Fatalf("want hint %q, got %v", testCase.expectedHint, err)
			}
		})
	}
}

func TestParseJSONOptionsRequiresListedParentWithPrimaryKey(t *testing.T) {
	testCases := map[string]struct {
		jsonOptions   map[string]any
		expectedError string
	}{
		"parent not listed": {
			jsonOptions:   map[string]any{"journeys.steps": nil},
			expectedError: "json_options.journeys.steps: also list journeys, with a primary_key_field",
		},
		"parent without primary key": {
			jsonOptions: map[string]any{
				"journeys":                   map[string]any{"primary_key_field": "id"},
				"journeys.steps":             nil,
				"journeys.steps.completions": nil,
			},
			expectedError: "json_options.journeys.steps.completions: journeys.steps needs a primary_key_field",
		},
		"empty step in path": {
			jsonOptions:   map[string]any{"journeys..steps": nil},
			expectedError: "empty step in table path",
		},
		"file listed twice": {
			jsonOptions:   map[string]any{"journeys": nil, "Journeys": nil},
			expectedError: "listed twice",
		},
	}
	for name, testCase := range testCases {
		t.Run(name, func(t *testing.T) {
			_, err := ParseJSONOptions(map[string]any{"json_options": testCase.jsonOptions})
			if err == nil || !strings.Contains(err.Error(), testCase.expectedError) {
				t.Fatalf("want error containing %q, got %v", testCase.expectedError, err)
			}
		})
	}
}

func TestParseJSONOptionsBuildsTablesFromPaths(t *testing.T) {
	config := map[string]any{"json_options": map[string]any{
		"Journeys":                    map[string]any{"primary_key_field": "id"},
		"Journeys.steps":              map[string]any{"primary_key_field": "step_nr"},
		"Journeys.steps.completions":  nil,
		"Journeys.attributes":         map[string]any{"primary_key_field": "code"},
		"Journeys.attributes.options": map[string]any{},
	}}
	optionsByFile, err := ParseJSONOptions(config)
	if err != nil {
		t.Fatal(err)
	}

	journeys := optionsByFile["journeys"] // file names are matched in lowercase
	steps := journeys.Children["steps"]
	attributes := journeys.Children["attributes"]
	if journeys.PrimaryKeyField != "id" || steps == nil || attributes == nil {
		t.Fatalf("journeys: unexpected options %+v", journeys)
	}
	if steps.PrimaryKeyField != "step_nr" || steps.Children["completions"] == nil {
		t.Errorf("journeys.steps: unexpected options %+v", steps)
	}
	if attributes.PrimaryKeyField != "code" || attributes.Children["options"] == nil {
		t.Errorf("journeys.attributes: unexpected options %+v", attributes)
	}
}

func TestParseJSONOptionsAcceptsExampleConfig(t *testing.T) {
	content, err := os.ReadFile("../../config/config.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var exampleConfig struct {
		Sources map[string]map[string]any `yaml:"sources"`
	}
	if err := yaml.Unmarshal(content, &exampleConfig); err != nil {
		t.Fatal(err)
	}
	for sourceName, sourceConfig := range exampleConfig.Sources {
		if _, err := ParseJSONOptions(sourceConfig); err != nil {
			t.Errorf("source %s: %v", sourceName, err)
		}
	}
}

func TestLoadIdentifiesStepsByJourneyAndStepNumber(t *testing.T) {
	database := openTestDatabase(t)
	records := parseTestRecords(t, journeysExport)
	if err := newTestLoader().Load(database, "pja_journeys", records, journeysWithStepsAndCompletions(), false); err != nil {
		t.Fatal(err)
	}

	// Both journeys have a step 1 and a step 2: all four steps load.
	if stepCount := countRows(t, database, `SELECT COUNT(*) FROM "pja_journeys_steps"`); stepCount != 4 {
		t.Errorf("steps = %d, want 4", stepCount)
	}

	// Each completion finds its own step by joining on journey id and step number.
	var completedSteps []struct {
		JourneyID   string `db:"pja_journeys_id"`
		StepName    string `db:"name"`
		CompletedAt string `db:"completed_at"`
	}
	joinQuery := `SELECT completion."pja_journeys_id", step."name", completion."completed_at"
		FROM "pja_journeys_steps_completions" AS completion
		JOIN "pja_journeys_steps" AS step
		  ON completion."pja_journeys_id" = step."pja_journeys_id"
		 AND completion."pja_journeys_steps_step_nr" = step."step_nr"
		ORDER BY completion."completed_at"`
	if err := database.Select(&completedSteps, joinQuery); err != nil {
		t.Fatal(err)
	}
	expected := []string{"101 Intakegesprek 2025-01-05", "101 Operatie 2025-02-10", "102 Intakegesprek 2025-03-01"}
	var actual []string
	for _, completedStep := range completedSteps {
		actual = append(actual, completedStep.JourneyID+" "+completedStep.StepName+" "+completedStep.CompletedAt)
	}
	if strings.Join(actual, "; ") != strings.Join(expected, "; ") {
		t.Errorf("completions joined to steps = %v, want %v", actual, expected)
	}
}

func TestLoadRejectsStepNumberTwiceInOneJourney(t *testing.T) {
	database := openTestDatabase(t)
	var logOutput bytes.Buffer
	loader := NewLoader("pja", nil, zerolog.New(&logOutput))
	if err := loader.Load(database, "pja_journeys", parseTestRecords(t, journeysExport), journeysWithStepsAndCompletions(), false); err != nil {
		t.Fatal(err)
	}

	// Journey 102 now has step 1 twice: no key can tell which completion belongs to which step 1.
	badExport := `[
		{"id": 101, "steps": [{"step_nr": 1, "name": "Intakegesprek", "completions": []}]},
		{"id": 102, "steps": [
			{"step_nr": 1, "name": "Intakegesprek", "completions": []},
			{"step_nr": 1, "name": "Nacontrole",    "completions": []}]}
	]`
	if err := loader.Load(database, "pja_journeys", parseTestRecords(t, badExport), journeysWithStepsAndCompletions(), false); err != nil {
		t.Fatal(err) // a failing list table is logged; the journeys themselves load
	}

	for _, expected := range []string{"unique per pja_journeys_id", "1 duplicate value(s), e.g. (102, 1)"} {
		if !strings.Contains(logOutput.String(), expected) {
			t.Errorf("log does not mention %q:\n%s", expected, logOutput.String())
		}
	}
	if stepCount := countRows(t, database, `SELECT COUNT(*) FROM "pja_journeys_steps"`); stepCount != 4 {
		t.Errorf("steps = %d after a rejected load, want the previous 4", stepCount)
	}
}

func TestLoadGivesThirdLevelTheKeysOfAllLevelsAbove(t *testing.T) {
	database := openTestDatabase(t)
	// Like journey_attribute_options in PJA: a journey has attributes, an attribute has options.
	export := `[
		{"id": 101, "attributes": [
			{"code": "pijnscore", "options": [{"value": "0-3"}, {"value": "4-10"}]}]},
		{"id": 102, "attributes": [
			{"code": "pijnscore", "options": [{"value": "0-3"}]},
			{"code": "mobiliteit", "options": [{"value": "zelfstandig"}]}]}
	]`
	tableConfig := JSONFileConfig{PrimaryKeyField: "id", Children: map[string]*JSONFileConfig{
		"attributes": {PrimaryKeyField: "code", Children: map[string]*JSONFileConfig{"options": {}}},
	}}
	if err := newTestLoader().Load(database, "pja_journeys", parseTestRecords(t, export), tableConfig, false); err != nil {
		t.Fatal(err)
	}

	optionCount := countRows(t, database, `SELECT COUNT(*) FROM "pja_journeys_attributes_options"
		WHERE "pja_journeys_id" = '102' AND "pja_journeys_attributes_code" = 'pijnscore'`)
	if optionCount != 1 {
		t.Errorf("options of pijnscore in journey 102 = %d, want 1", optionCount)
	}
	if attributeCount := countRows(t, database, `SELECT COUNT(*) FROM "pja_journeys_attributes"`); attributeCount != 3 {
		t.Errorf("attributes = %d, want 3 (pijnscore in both journeys)", attributeCount)
	}
}

func TestIncrementalLoadReplacesOnlyTheReloadedJourney(t *testing.T) {
	database := openTestDatabase(t)
	loader := newTestLoader()
	if err := loader.Load(database, "pja_journeys", parseTestRecords(t, journeysExport), journeysWithStepsAndCompletions(), false); err != nil {
		t.Fatal(err)
	}

	// Journey 101 changed: step 2 was renamed and is no longer completed. Journey 102 is not sent.
	changedJourney := `[
		{"id": 101, "patient": "A", "steps": [
			{"step_nr": 1, "name": "Intakegesprek",        "completions": [{"completed_at": "2025-01-05"}]},
			{"step_nr": 2, "name": "Operatie (verplaatst)", "completions": []}]}
	]`
	if err := loader.Load(database, "pja_journeys", parseTestRecords(t, changedJourney), journeysWithStepsAndCompletions(), true); err != nil {
		t.Fatal(err)
	}

	checks := map[string]int{
		`SELECT COUNT(*) FROM "pja_journeys"`: 2,
		`SELECT COUNT(*) FROM "pja_journeys_steps" WHERE "pja_journeys_id" = '101' AND "name" = 'Operatie (verplaatst)'`: 1,
		`SELECT COUNT(*) FROM "pja_journeys_steps" WHERE "pja_journeys_id" = '101'`:                                      2,
		`SELECT COUNT(*) FROM "pja_journeys_steps" WHERE "pja_journeys_id" = '102'`:                                      2,
		`SELECT COUNT(*) FROM "pja_journeys_steps_completions" WHERE "pja_journeys_id" = '101'`:                          1,
		`SELECT COUNT(*) FROM "pja_journeys_steps_completions" WHERE "pja_journeys_id" = '102'`:                          1,
	}
	for query, expectedCount := range checks {
		if actualCount := countRows(t, database, query); actualCount != expectedCount {
			t.Errorf("%s = %d, want %d", query, actualCount, expectedCount)
		}
	}
}

func TestLoadLinksChildRowsToParentKey(t *testing.T) {
	database := openTestDatabase(t)
	records := []map[string]any{
		{"id": "j1", "steps": []any{map[string]any{"name": "intake"}, map[string]any{"name": "follow-up"}}},
		{"id": "j2", "steps": []any{map[string]any{"name": "intake"}}},
	}
	err := newTestLoader().Load(database, "pja_journeys", records, journeysWithSteps(), false)
	if err != nil {
		t.Fatal(err)
	}

	var linkedToFirstJourney int
	query := `SELECT COUNT(*) FROM "pja_journeys_steps" WHERE "pja_journeys_id" = 'j1'`
	if err := database.Get(&linkedToFirstJourney, query); err != nil {
		t.Fatal(err)
	}
	if linkedToFirstJourney != 2 {
		t.Errorf("steps linked to j1 = %d, want 2", linkedToFirstJourney)
	}
}

func TestLoadRejectsMissingAndDuplicateKeysWithoutTouchingTable(t *testing.T) {
	database := openTestDatabase(t)
	loader := newTestLoader()
	validRecords := []map[string]any{{"id": "j1"}, {"id": "j2"}}
	if err := loader.Load(database, "pja_journeys", validRecords, journeysWithSteps(), false); err != nil {
		t.Fatal(err)
	}

	badRecords := []map[string]any{{"id": "j3"}, {"id": "j3"}, {"name": "no key"}}
	err := loader.Load(database, "pja_journeys", badRecords, journeysWithSteps(), false)
	if err == nil {
		t.Fatal("want error for missing and duplicate keys, got nil")
	}
	for _, expected := range []string{"1 record(s) without a value", "1 duplicate value(s), e.g. j3"} {
		if !strings.Contains(err.Error(), expected) {
			t.Errorf("error %q does not mention %q", err, expected)
		}
	}

	var rowCount int
	if err := database.Get(&rowCount, `SELECT COUNT(*) FROM "pja_journeys"`); err != nil {
		t.Fatal(err)
	}
	if rowCount != len(validRecords) {
		t.Errorf("table has %d rows after a rejected load, want the previous %d", rowCount, len(validRecords))
	}
}

func TestLoadStoresNumericKeysExactlyAsInSource(t *testing.T) {
	database := openTestDatabase(t)
	fileContent := []byte(`[
		{"id": 111, "steps": [{"name": "intake"}]},
		{"id": 1234567, "steps": [{"name": "intake"}]},
		{"id": 9007199254740993, "steps": [{"name": "intake"}]}
	]`)
	records, err := parseJSONRecords(fileContent)
	if err != nil {
		t.Fatal(err)
	}
	if err := newTestLoader().Load(database, "pja_journeys", records, journeysWithSteps(), false); err != nil {
		t.Fatal(err)
	}

	var parentKeys []string
	if err := database.Select(&parentKeys, `SELECT "id" FROM "pja_journeys" ORDER BY LENGTH("id")`); err != nil {
		t.Fatal(err)
	}
	expectedKeys := []string{"111", "1234567", "9007199254740993"}
	if strings.Join(parentKeys, ",") != strings.Join(expectedKeys, ",") {
		t.Errorf("parent keys = %v, want %v (no .0, no exponent, no rounding)", parentKeys, expectedKeys)
	}

	// A plain join, without casting, must find every child row.
	var joinedRows int
	joinQuery := `SELECT COUNT(*) FROM "pja_journeys_steps" AS step
		JOIN "pja_journeys" AS journey ON step."pja_journeys_id" = journey."id"`
	if err := database.Get(&joinedRows, joinQuery); err != nil {
		t.Fatal(err)
	}
	if joinedRows != len(expectedKeys) {
		t.Errorf("joined child rows = %d, want %d", joinedRows, len(expectedKeys))
	}
}

func TestFullLoadEmptiesListTableWhenNoAlertHasCareActions(t *testing.T) {
	database := openTestDatabase(t)
	loader := newTestLoader()
	// Monday: alert a1 has two care actions, alert a2 none.
	monday := `[
		{"id": "a1", "status": "processed", "careActions": [
			{"uuid": "c1", "type": "called_patient"},
			{"uuid": "c2", "type": "adjusted_medication"}]},
		{"id": "a2", "status": "open", "careActions": []}
	]`
	if err := loader.Load(database, "luscii_alerts", parseTestRecords(t, monday), alertsWithCareActions(), false); err != nil {
		t.Fatal(err)
	}
	if careActionCount := countRows(t, database, `SELECT COUNT(*) FROM "luscii_alerts_careActions"`); careActionCount != 2 {
		t.Fatalf("care actions on Monday = %d, want 2", careActionCount)
	}

	// Tuesday: no alert has care actions (empty, null or absent). Monday's rows must not remain.
	tuesday := `[
		{"id": "a1", "status": "processed", "careActions": []},
		{"id": "a2", "status": "open",      "careActions": null},
		{"id": "a3", "status": "open"}
	]`
	if err := loader.Load(database, "luscii_alerts", parseTestRecords(t, tuesday), alertsWithCareActions(), false); err != nil {
		t.Fatal(err)
	}
	if careActionCount := countRows(t, database, `SELECT COUNT(*) FROM "luscii_alerts_careActions"`); careActionCount != 0 {
		t.Errorf("care actions on Tuesday = %d, want 0", careActionCount)
	}
	if columns := tableColumns(t, database, "luscii_alerts"); slices.Contains(columns, "careActions") {
		t.Errorf("luscii_alerts has a column careActions %v; the care actions have their own table", columns)
	}
}

func TestFullLoadCreatesListTableWithKeyColumnsWhenNoAlertHasCareActions(t *testing.T) {
	database := openTestDatabase(t)
	export := `[{"id": "a1", "status": "open", "careActions": []}]`
	if err := newTestLoader().Load(database, "luscii_alerts", parseTestRecords(t, export), alertsWithCareActions(), false); err != nil {
		t.Fatal(err)
	}

	// A query on the care actions must work, also when there are none yet.
	columns := tableColumns(t, database, "luscii_alerts_careActions")
	expectedColumns := []string{"luscii_alerts_id", "uuid"}
	if !slices.Equal(columns, expectedColumns) {
		t.Errorf("columns of the empty care action table = %v, want %v", columns, expectedColumns)
	}
}

func TestLoadWarnsWhenListTableHoldsNoObjects(t *testing.T) {
	database := openTestDatabase(t)
	var logOutput bytes.Buffer
	loader := NewLoader("luscii", nil, zerolog.New(&logOutput))
	// careActions is set as a list table, but one alert holds plain text instead of a list.
	export := `[
		{"id": "a1", "careActions": [{"uuid": "c1", "type": "called_patient"}]},
		{"id": "a2", "careActions": "gebeld met patiënt"}
	]`
	if err := loader.Load(database, "luscii_alerts", parseTestRecords(t, export), alertsWithCareActions(), false); err != nil {
		t.Fatal(err)
	}

	keptAsText := countRows(t, database, `SELECT COUNT(*) FROM "luscii_alerts" WHERE "careActions" = '"gebeld met patiënt"'`)
	if keptAsText != 1 {
		t.Errorf("alerts with careActions kept as JSON text = %d, want 1", keptAsText)
	}
	if !strings.Contains(logOutput.String(), "luscii_alerts_careActions is set as a list table") {
		t.Errorf("log does not warn about careActions:\n%s", logOutput.String())
	}
	if strings.Contains(logOutput.String(), "gebeld") {
		t.Errorf("log contains a value from the data:\n%s", logOutput.String())
	}
}

// alertsWithCareActions is the json_options of Luscii alerts whose care actions become a list
// table: alerts (key id) / alerts.careActions (key uuid). Data in the tests is synthetic.
func alertsWithCareActions() JSONFileConfig {
	return JSONFileConfig{PrimaryKeyField: "id", Children: map[string]*JSONFileConfig{
		"careActions": {PrimaryKeyField: "uuid"},
	}}
}

// tableColumns returns the column names of a table in SQLite, in table order.
func tableColumns(t *testing.T, database *sqlx.DB, table string) []string {
	t.Helper()
	var columns []string
	if err := database.Select(&columns, `SELECT name FROM pragma_table_info(?)`, table); err != nil {
		t.Fatal(err)
	}
	if len(columns) == 0 {
		t.Fatalf("table %s does not exist", table)
	}
	return columns
}

// journeysExport is a synthetic journeys.json: two journeys that both have a step 1 and a
// step 2. Step numbers are unique within a journey, not over all journeys.
const journeysExport = `[
	{"id": 101, "patient": "A", "steps": [
		{"step_nr": 1, "name": "Intakegesprek", "completions": [{"completed_at": "2025-01-05"}]},
		{"step_nr": 2, "name": "Operatie",      "completions": [{"completed_at": "2025-02-10"}]}]},
	{"id": 102, "patient": "B", "steps": [
		{"step_nr": 1, "name": "Intakegesprek", "completions": [{"completed_at": "2025-03-01"}]},
		{"step_nr": 2, "name": "Nacontrole",    "completions": []}]}
]`

// journeysWithSteps is the json_options of a journeys file whose steps become a list table.
func journeysWithSteps() JSONFileConfig {
	return JSONFileConfig{PrimaryKeyField: "id", Children: map[string]*JSONFileConfig{"steps": {}}}
}

// journeysWithStepsAndCompletions splits journeys into three tables, as the config
// journeys / journeys.steps (key step_nr) / journeys.steps.completions does.
func journeysWithStepsAndCompletions() JSONFileConfig {
	return JSONFileConfig{PrimaryKeyField: "id", Children: map[string]*JSONFileConfig{
		"steps": {PrimaryKeyField: "step_nr", Children: map[string]*JSONFileConfig{"completions": {}}},
	}}
}

// parseTestRecords parses a JSON export the way the local source does.
func parseTestRecords(t *testing.T, export string) []map[string]any {
	t.Helper()
	records, err := parseJSONRecords([]byte(export))
	if err != nil {
		t.Fatal(err)
	}
	return records
}

// countRows runs a COUNT(*) query.
func countRows(t *testing.T, database *sqlx.DB, query string) int {
	t.Helper()
	var rowCount int
	if err := database.Get(&rowCount, query); err != nil {
		t.Fatal(err)
	}
	return rowCount
}

func newTestLoader() *Loader {
	return NewLoader("pja", nil, zerolog.Nop())
}

// openTestDatabase opens an in-memory SQLite database that lives for the duration of the test.
func openTestDatabase(t *testing.T) *sqlx.DB {
	t.Helper()
	database, err := sqlx.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	database.SetMaxOpenConns(1) // every new connection to :memory: would be a separate, empty database
	t.Cleanup(func() { database.Close() })
	return database
}
