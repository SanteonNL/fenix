package config

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// renamedSourceTypes maps an old source type to the hint for its new form.
var renamedSourceTypes = map[string]string{
	"local":  "type local is now local_files",
	"sftp":   "type sftp is now sftp_files",
	"luscii": "type luscii is now type api with application: luscii",
}

// replacedSourceFields maps an old source field to the hint for its new form.
var replacedSourceFields = map[string]string{
	"json_options": "json_options is replaced by tables: one entry per table, with its file (or endpoint) and primary_key; see config/config.example.yaml",
	"endpoints":    "endpoints is replaced by tables: give each table its endpoint, for example tables: luscii_patients: endpoint: /v1/patients",
	"delimiter":    "delimiter now belongs to the CSV file's table: tables.<table>.delimiter",
}

// replacedTableFields maps an old option of a table to the hint for its new form.
var replacedTableFields = map[string]string{
	"primary_key_field": "primary_key_field is now primary_key",
	"id_field":          "id_field is now primary_key",
	"children":          "children is no longer used: list each table as its own entry, for example pja_journeys.steps",
}

// checkOldSourceFields returns an error with a hint for every field of an older config
// version, so a user updating Fenix sees what to change instead of a bare "field not found".
func checkOldSourceFields(data []byte) error {
	var oldConfig struct {
		Sources map[string]map[string]any `yaml:"sources"`
	}
	if err := yaml.Unmarshal(data, &oldConfig); err != nil {
		return nil // the strict decode reports the syntax error
	}

	var problems []string
	for _, sourceName := range sortedKeys(oldConfig.Sources) {
		sourceFields := oldConfig.Sources[sourceName]
		if sourceType, _ := sourceFields["type"].(string); renamedSourceTypes[sourceType] != "" {
			problems = append(problems, fmt.Sprintf("sources.%s: %s", sourceName, renamedSourceTypes[sourceType]))
		}
		for _, field := range sortedKeys(sourceFields) {
			if hint := replacedSourceFields[field]; hint != "" {
				problems = append(problems, fmt.Sprintf("sources.%s: %s", sourceName, hint))
			}
		}
		tables, _ := sourceFields["tables"].(map[string]any)
		for _, tableName := range sortedKeys(tables) {
			tableFields, _ := tables[tableName].(map[string]any)
			for _, field := range sortedKeys(tableFields) {
				if hint := replacedTableFields[field]; hint != "" {
					problems = append(problems, fmt.Sprintf("sources.%s.tables.%s: %s", sourceName, tableName, hint))
				}
			}
		}
	}
	if len(problems) == 0 {
		return nil
	}
	return errors.New("the config uses names from an older version of Fenix:\n  - " + strings.Join(problems, "\n  - "))
}

// validateSources checks what concerns more than one source: every table name becomes one
// table in the staging database, so it may occur only once over all sources. Upper and lower
// case do not count, and a dot becomes "_" (pja_journeys.steps and pja_journeys_steps are the
// same table). The checks within one source run when the source is built.
func validateSources(sources SourcesConfig) error {
	type tableOwner struct{ sourceName, tableName string }
	owners := map[string]tableOwner{}
	var problems []string
	for _, sourceName := range sortedKeys(sources) {
		sourceConfig := sources[sourceName]
		if sourceConfig.Type == "sqldb" && len(sourceConfig.Tables) > 0 {
			problems = append(problems, fmt.Sprintf("sources.%s: tables is not used by type sqldb; its tables come from the .sql files", sourceName))
		}
		for _, tableName := range sortedKeys(sourceConfig.Tables) {
			databaseName := strings.ToLower(strings.ReplaceAll(tableName, ".", "_"))
			if owner, isTaken := owners[databaseName]; isTaken {
				problems = append(problems, fmt.Sprintf("sources.%s.tables.%s and sources.%s.tables.%s both become table %s in the staging database; give one of them another name",
					owner.sourceName, owner.tableName, sourceName, tableName, databaseName))
				continue
			}
			owners[databaseName] = tableOwner{sourceName, tableName}
		}
	}
	if len(problems) == 0 {
		return nil
	}
	return errors.New(strings.Join(problems, "; "))
}

// sortedKeys returns the keys of a map in a fixed order, so messages are the same on every run.
func sortedKeys[Value any](values map[string]Value) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
