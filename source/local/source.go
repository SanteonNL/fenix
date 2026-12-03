package local

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/SanteonNL/fenix/source"
	"github.com/jmoiron/sqlx"
	"github.com/rs/zerolog"
)

// JSONFileConfig controls how the records of one JSON file, or of one list within them, are
// split over tables. Lists in Children become separate list tables that carry the keys of
// the tables above them; each can itself have lists. All other arrays are stored as JSON text.
// ParseJSONOptions builds this tree from the flat json_options entries.
type JSONFileConfig struct {
	// PrimaryKeyField is the record field that identifies a record. In a top-level table it is
	// unique over all records; in a list table it is unique within one record of the table
	// above (step 1 occurs in every journey). Required when Children is not empty.
	PrimaryKeyField string
	Children        map[string]*JSONFileConfig // list field name → options of its list table
}

// Source reads all files from a local directory into the staging database.
// Format is detected by extension: .json and .csv are supported.
// Table name: <sourceName>_<filename_without_extension>.
//
// JSON: unwraps {"data": [...]} or bare array; nested objects are flattened
// with "_" separators; arrays are stored as JSON text.
// JSON with a matching JSONFileConfig: fields in Children become child tables (recursive).
// CSV: first row is treated as the header.
type Source struct {
	name        string
	dir         string
	delimiter   rune
	jsonOptions map[string]JSONFileConfig // keyed by lower-cased file base name (no ext)
	fileWriter  source.FileWriter
	log         zerolog.Logger
}

// SetFileWriter configures file-based staging output alongside the database.
func (s *Source) SetFileWriter(w source.FileWriter) {
	s.fileWriter = w
}

func New(name, dir string, delimiter rune, jsonOptions map[string]JSONFileConfig, log zerolog.Logger) *Source {
	if delimiter == 0 {
		delimiter = ','
	}
	return &Source{name: name, dir: dir, delimiter: delimiter, jsonOptions: jsonOptions, log: log}
}

func (s *Source) Load(_ context.Context, db *sqlx.DB) error {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return fmt.Errorf("local source %q: read dir: %w", s.name, err)
	}

	matched := 0
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		base := strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
		table := strings.ToLower(s.name + "_" + base)
		path := filepath.Join(s.dir, e.Name())

		var loadErr error
		switch strings.ToLower(filepath.Ext(e.Name())) {
		case ".json":
			loadErr = s.loadJSON(db, path, table)
		case ".csv":
			loadErr = s.loadCSV(db, path, table)
		default:
			continue
		}
		matched++
		if loadErr != nil {
			s.log.Error().Err(loadErr).Str("file", e.Name()).Str("table", table).Msg("local: load failed")
		}
	}
	if matched == 0 {
		s.log.Warn().Str("source", s.name).Str("dir", s.dir).Msg("local: no files found in source, nothing loaded")
	}
	return nil
}

// loadJSON reads a JSON file, unwraps the {"data":[...]} envelope if present,
// flattens each record, and inserts into the staging database.
// If a JSONFileConfig is configured for this file, fields in Children become
// separate child tables (recursively); otherwise the generic flattenMap strategy is used.
func (s *Source) loadJSON(db *sqlx.DB, path, table string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	records, err := parseJSONRecords(data)
	if err != nil {
		return fmt.Errorf("parse %s: %w", filepath.Base(path), err)
	}
	if len(records) == 0 {
		s.log.Warn().Str("file", filepath.Base(path)).Msg("local: no records")
		return nil
	}

	base := strings.ToLower(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
	if cfg, ok := s.jsonOptions[base]; ok {
		return NewLoader(s.name, s.fileWriter, s.log).Load(db, table, records, cfg, false)
	}

	flat := make([]map[string]interface{}, 0, len(records))
	for _, r := range records {
		f := make(map[string]interface{})
		flattenMap("", r, f)
		flat = append(flat, f)
	}

	cols := columnSet(flat)
	if err := recreate(db, table, cols); err != nil {
		return err
	}
	for _, row := range flat {
		if err := insertRow(db, table, cols, row); err != nil {
			s.log.Error().Err(err).Str("table", table).Msg("local: insert failed")
		}
	}
	s.log.Info().Str("source", s.name).Str("type", "local").Str("table", table).Str("mode", "full").Int("rows", len(flat)).Msg("source: loaded")

	if s.fileWriter != nil {
		if err := s.fileWriter.WriteTableFull(table, cols, flat); err != nil {
			s.log.Warn().Err(err).Str("table", table).Msg("local: csv write failed")
		}
		if err := s.fileWriter.WriteJSONFull(table, records); err != nil {
			s.log.Warn().Err(err).Str("table", table).Msg("local: json write failed")
		}
	}
	return nil
}


// loadCSV reads a CSV file (first row = header) and inserts into the staging database.
func (s *Source) loadCSV(db *sqlx.DB, path, table string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	r := csv.NewReader(f)
	r.Comma = s.delimiter
	r.LazyQuotes = true
	records, err := r.ReadAll()
	if err != nil {
		return fmt.Errorf("read %s: %w", filepath.Base(path), err)
	}
	if len(records) < 1 {
		s.log.Warn().Str("file", filepath.Base(path)).Msg("local: empty CSV")
		return nil
	}

	headers := sanitise(records[0])
	rawRows := records[1:]

	allRows := make([]map[string]interface{}, 0, len(rawRows))
	for _, rec := range rawRows {
		row := make(map[string]interface{}, len(headers))
		for i, h := range headers {
			if i < len(rec) {
				row[h] = rec[i]
			}
		}
		allRows = append(allRows, row)
	}

	if err := recreate(db, table, headers); err != nil {
		return err
	}
	for _, row := range allRows {
		if err := insertRow(db, table, headers, row); err != nil {
			s.log.Error().Err(err).Str("table", table).Msg("local: insert failed")
		}
	}
	s.log.Info().Str("source", s.name).Str("type", "local").Str("table", table).Str("mode", "full").Int("rows", len(allRows)).Msg("source: loaded")

	if s.fileWriter != nil {
		if err := s.fileWriter.WriteTableFull(table, headers, allRows); err != nil {
			s.log.Warn().Err(err).Str("table", table).Msg("local: csv write failed")
		}
	}
	return nil
}

// parseJSONRecords unwraps {"data":[...]} or a bare [...]. Numbers are kept as
// json.Number, so they keep their original digits (no float rounding or ".0").
func parseJSONRecords(data []byte) ([]map[string]any, error) {
	var wrapper struct {
		Data []map[string]any `json:"data"`
	}
	if err := decodeJSONKeepingNumbers(data, &wrapper); err == nil && wrapper.Data != nil {
		return wrapper.Data, nil
	}
	var records []map[string]any
	if err := decodeJSONKeepingNumbers(data, &records); err != nil {
		return nil, err
	}
	return records, nil
}

// decodeJSONKeepingNumbers decodes JSON like json.Unmarshal, but reads numbers as json.Number.
func decodeJSONKeepingNumbers(data []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	return decoder.Decode(target)
}

// flattenMap inlines nested maps with "_" separators; arrays become JSON text.
func flattenMap(prefix string, src map[string]interface{}, dst map[string]interface{}) {
	for k, v := range src {
		key := k
		if prefix != "" {
			key = prefix + "_" + k
		}
		switch val := v.(type) {
		case map[string]interface{}:
			flattenMap(key, val, dst)
		case []interface{}:
			b, _ := json.Marshal(val)
			dst[key] = string(b)
		default:
			dst[key] = v
		}
	}
}

// asObjectArray returns v as a slice of maps if it is a non-empty JSON array
// whose every element is an object. Returns false for mixed or primitive arrays.
func asObjectArray(v interface{}) ([]map[string]interface{}, bool) {
	arr, ok := v.([]interface{})
	if !ok || len(arr) == 0 {
		return nil, false
	}
	result := make([]map[string]interface{}, 0, len(arr))
	for _, item := range arr {
		m, ok := item.(map[string]interface{})
		if !ok {
			return nil, false
		}
		result = append(result, m)
	}
	return result, true
}

func sanitise(headers []string) []string {
	out := make([]string, len(headers))
	for i, h := range headers {
		h = strings.TrimSpace(h)
		h = strings.ReplaceAll(h, " ", "_")
		h = strings.ReplaceAll(h, `"`, "")
		out[i] = h
	}
	return out
}

func columnSet(rows []map[string]interface{}) []string {
	seen := make(map[string]struct{})
	for _, r := range rows {
		for k := range r {
			seen[k] = struct{}{}
		}
	}
	cols := make([]string, 0, len(seen))
	for k := range seen {
		cols = append(cols, k)
	}
	for i := 1; i < len(cols); i++ {
		for j := i; j > 0 && cols[j] < cols[j-1]; j-- {
			cols[j], cols[j-1] = cols[j-1], cols[j]
		}
	}
	return cols
}

func textType(db *sqlx.DB) string {
	if db.DriverName() == "sqlserver" {
		return "NVARCHAR(MAX)"
	}
	return "TEXT"
}

func recreate(db *sqlx.DB, table string, cols []string) error {
	_, _ = db.Exec(fmt.Sprintf("DROP TABLE IF EXISTS %s", quoted(table)))
	t := textType(db)
	defs := make([]string, len(cols))
	for i, c := range cols {
		defs[i] = c + " " + t
	}
	_, err := db.Exec(fmt.Sprintf("CREATE TABLE %s (%s)", quoted(table), strings.Join(defs, ", ")))
	return err
}

func insertRow(db *sqlx.DB, table string, cols []string, row map[string]interface{}) error {
	placeholders := make([]string, len(cols))
	vals := make([]interface{}, len(cols))
	for i, c := range cols {
		placeholders[i] = "?"
		vals[i] = source.StagingValue(row[c])
	}
	sql := db.Rebind(fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)",
		quoted(table),
		strings.Join(cols, ", "),
		strings.Join(placeholders, ", ")))
	_, err := db.Exec(sql, vals...)
	return err
}

func quoted(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, ``) + `"`
}

// tablePathSeparator separates the steps of a table path in json_options: `journeys.steps`
// is the list "steps" in every record of journeys.json.
const tablePathSeparator = "."

// ParseJSONOptions parses the json_options config block into one JSONFileConfig tree per
// file base name. Every entry is one table, named by its path in the JSON:
//
//	journeys:                    # file journeys.json → table <source>_journeys
//	  primary_key_field: id
//	journeys.steps:              # list "steps" in every journey → <source>_journeys_steps
//	  primary_key_field: step_nr # unique within one journey
//	journeys.steps.completions:  # list "completions" in every step
//
// It returns an error for unknown options, for the old names `id_field` and `children`, and
// for a list table whose parent is not listed with a primary_key_field, so a
// misconfiguration stops the source at startup.
func ParseJSONOptions(config map[string]any) (map[string]JSONFileConfig, error) {
	rawOptions, isMap := config["json_options"].(map[string]any)
	if !isMap {
		return nil, nil
	}

	tablesByPath := make(map[string]*JSONFileConfig, len(rawOptions))
	optionsByFile := map[string]JSONFileConfig{}
	for _, tablePath := range tablePathsParentsFirst(rawOptions) {
		tableConfig, err := parseTableOptions(rawOptions[tablePath])
		if err != nil {
			return nil, fmt.Errorf("json_options.%s: %w", tablePath, err)
		}
		pathSteps, err := splitTablePath(tablePath)
		if err != nil {
			return nil, fmt.Errorf("json_options.%s: %w", tablePath, err)
		}
		normalizedPath := strings.Join(pathSteps, tablePathSeparator)
		if _, isListedTwice := tablesByPath[normalizedPath]; isListedTwice {
			return nil, fmt.Errorf("json_options.%s: listed twice (file names are matched in lowercase)", tablePath)
		}
		tablesByPath[normalizedPath] = &tableConfig

		if len(pathSteps) == 1 {
			continue // a file; linked into optionsByFile once its lists are attached
		}
		parentPath := strings.Join(pathSteps[:len(pathSteps)-1], tablePathSeparator)
		if err := attachListTable(tablesByPath, parentPath, pathSteps[len(pathSteps)-1], &tableConfig); err != nil {
			return nil, fmt.Errorf("json_options.%s: %w", tablePath, err)
		}
	}
	for tablePath, tableConfig := range tablesByPath {
		if !strings.Contains(tablePath, tablePathSeparator) {
			optionsByFile[tablePath] = *tableConfig
		}
	}
	return optionsByFile, nil
}

// tablePathsParentsFirst returns the table paths sorted so that every parent comes before
// its lists, and in a fixed order, so errors are the same on every run.
func tablePathsParentsFirst(rawOptions map[string]any) []string {
	tablePaths := make([]string, 0, len(rawOptions))
	for tablePath := range rawOptions {
		tablePaths = append(tablePaths, tablePath)
	}
	slices.SortFunc(tablePaths, func(first, second string) int {
		depthDifference := strings.Count(first, tablePathSeparator) - strings.Count(second, tablePathSeparator)
		if depthDifference != 0 {
			return depthDifference
		}
		return strings.Compare(first, second)
	})
	return tablePaths
}

// splitTablePath splits a table path into its steps. The file name is matched in lowercase,
// like the file names in the source directory; list names are JSON field names and keep
// their case.
func splitTablePath(tablePath string) ([]string, error) {
	pathSteps := strings.Split(tablePath, tablePathSeparator)
	if slices.Contains(pathSteps, "") {
		return nil, fmt.Errorf("empty step in table path; write it as file.list, for example journeys.steps")
	}
	pathSteps[0] = strings.ToLower(pathSteps[0])
	return pathSteps, nil
}

// attachListTable adds a list table to its parent. The parent must be listed and have a
// primary_key_field, because the rows of the list table link to it through that key.
func attachListTable(tablesByPath map[string]*JSONFileConfig, parentPath, listField string, listConfig *JSONFileConfig) error {
	parentConfig, isListed := tablesByPath[parentPath]
	if !isListed {
		return fmt.Errorf("also list %s, with a primary_key_field; the rows of this table link to it", parentPath)
	}
	if parentConfig.PrimaryKeyField == "" {
		return fmt.Errorf("%s needs a primary_key_field; the rows of this table link to it", parentPath)
	}
	if parentConfig.Children == nil {
		parentConfig.Children = map[string]*JSONFileConfig{}
	}
	parentConfig.Children[listField] = listConfig
	return nil
}

// parseTableOptions parses the options of one table. An empty value (nil or {}) means: a
// table without a primary key.
func parseTableOptions(rawValue any) (JSONFileConfig, error) {
	if rawValue == nil {
		return JSONFileConfig{}, nil
	}
	options, isMap := rawValue.(map[string]any)
	if !isMap {
		return JSONFileConfig{}, fmt.Errorf("expected primary_key_field, got %v", rawValue)
	}
	if err := checkTableOptionKeys(options); err != nil {
		return JSONFileConfig{}, err
	}
	rawPrimaryKeyField, isSet := options["primary_key_field"]
	primaryKeyField, isText := rawPrimaryKeyField.(string)
	if isSet && !isText {
		return JSONFileConfig{}, fmt.Errorf("primary_key_field: expected a field name, got %v", rawPrimaryKeyField)
	}
	return JSONFileConfig{PrimaryKeyField: primaryKeyField}, nil
}

// checkTableOptionKeys rejects unknown options, with a hint for the old names.
func checkTableOptionKeys(options map[string]any) error {
	for key := range options {
		switch key {
		case "primary_key_field":
		case "id_field":
			return fmt.Errorf("id_field has been renamed to primary_key_field")
		case "children":
			return fmt.Errorf("children is no longer used: list each table as its own entry, for example journeys.steps")
		default:
			return fmt.Errorf("unknown option %q (allowed: primary_key_field)", key)
		}
	}
	return nil
}

// Constructor for registry-based source instantiation.
func constructor(name string, config map[string]interface{}, log zerolog.Logger) (source.Source, error) {
	dir, ok := config["dir"].(string)
	if !ok || dir == "" {
		return nil, fmt.Errorf("local source %q: missing or invalid 'dir'", name)
	}

	delimiter := ','
	if delim, ok := config["delimiter"].(string); ok && delim != "" {
		delimiter = rune(delim[0])
	}

	jsonOptions, err := ParseJSONOptions(config)
	if err != nil {
		return nil, fmt.Errorf("local source %q: %w", name, err)
	}
	return New(name, dir, delimiter, jsonOptions, log), nil
}

func init() {
	source.Register("local", constructor)
}
