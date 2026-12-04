// Tests for the source checks in the config: hints for names from an older config version,
// table names that must be unique over all sources, and the example config as a whole.
package config

import (
	"os"
	"strings"
	"testing"

	"github.com/SanteonNL/fenix/source/local"
)

func TestOldConfigNamesGiveAHint(t *testing.T) {
	oldConfig := []byte(`
sources:
  luscii:
    type: luscii
    endpoints:
      - path: /v1/patients
        table: luscii_patients
    json_options:
      luscii_patients:
        primary_key_field: id
  pja:
    type: local
    delimiter: ";"
    tables:
      pja_journeys:
        primary_key_field: id
`)
	err := checkOldSourceFields(oldConfig)
	if err == nil {
		t.Fatal("want an error for the old names, got nil")
	}
	for _, expectedHint := range []string{
		"sources.luscii: type luscii is now type api with application: luscii",
		"sources.luscii: endpoints is replaced by tables",
		"sources.luscii: json_options is replaced by tables",
		"sources.pja: type local is now local_files",
		"sources.pja: delimiter now belongs to the CSV file's table",
		"sources.pja.tables.pja_journeys: primary_key_field is now primary_key",
	} {
		if !strings.Contains(err.Error(), expectedHint) {
			t.Errorf("error does not contain %q:\n%v", expectedHint, err)
		}
	}
}

func TestTableNameMayOccurOnceOverAllSources(t *testing.T) {
	sources := SourcesConfig{
		"pja":     {Type: "local_files", Tables: map[string]*TableConfig{"pja_journeys.steps": nil}},
		"pja_oud": {Type: "local_files", Tables: map[string]*TableConfig{"PJA_journeys_steps": {File: "steps.json"}}},
	}
	err := validateSources(sources)
	if err == nil || !strings.Contains(err.Error(), "both become table pja_journeys_steps in the staging database") {
		t.Fatalf("want an error for two tables with the same database name, got %v", err)
	}
}

func TestExampleConfigIsValid(t *testing.T) {
	content, err := os.ReadFile("config.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if err := checkOldSourceFields(content); err != nil {
		t.Fatal(err)
	}
	var configuration Config
	if err := decodeStrict(content, &configuration); err != nil {
		t.Fatal(err)
	}
	if err := validateSources(configuration.Sources); err != nil {
		t.Fatal(err)
	}

	origins := map[string]local.DataOrigin{"local_files": local.FromFile, "sftp_files": local.FromFile, "api": local.FromEndpoint}
	for sourceName, sourceConfig := range configuration.Sources {
		origin, hasTables := origins[sourceConfig.Type]
		if !hasTables {
			continue
		}
		if _, err := local.BuildTables(tableSpecs(sourceConfig.Tables), origin); err != nil {
			t.Errorf("source %s: %v", sourceName, err)
		}
	}
}
