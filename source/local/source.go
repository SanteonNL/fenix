package local

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/SanteonNL/fenix/source"
	"github.com/jmoiron/sqlx"
	"github.com/rs/zerolog"
)

// TableConfig controls how the records of one file or endpoint, or of one list within them,
// are split over tables. Lists in ListTables become separate list tables that carry the keys
// of the tables above them; each can itself have lists. All other arrays are stored as JSON
// text. BuildTables builds this tree from the flat entries of the `tables` block.
type TableConfig struct {
	// PrimaryKeyField is the record field that identifies a record. In a top-level table it is
	// unique over all records; in a list table it is unique within one record of the table
	// above (step 1 occurs in every journey). Required when ListTables is not empty.
	PrimaryKeyField string
	ListTables      map[string]*TableConfig // list field name → options of its list table
}

// Source reads the files named in its `tables` block from a local directory into the
// staging database. Only listed files are read: a file in the directory without a table is
// reported in the log and skipped, and a listed file that is missing is an error.
//
// JSON: unwraps {"data": [...]} or a bare array; nested objects become columns with "_"
// separators; lists become list tables when listed, otherwise JSON text.
// CSV: the first row is the header.
type Source struct {
	name       string
	dir        string
	tables     []TopTable
	fileWriter source.FileWriter
	log        zerolog.Logger
}

// SetFileWriter configures file-based staging output alongside the database.
func (s *Source) SetFileWriter(w source.FileWriter) {
	s.fileWriter = w
}

// New creates a source that reads the files of tables from dir. Build tables with BuildTables.
func New(name, dir string, tables []TopTable, log zerolog.Logger) *Source {
	return &Source{name: name, dir: dir, tables: tables, log: log}
}

// Load reads every listed file into its table and ends with an overview per table. A file
// that is missing is "not delivered", not an error: a delivery may hold only some of the
// files. A file that fails is logged; the other files still load.
func (s *Source) Load(_ context.Context, db *sqlx.DB) error {
	s.reportUnlistedFiles()
	outcomes := make([]TableOutcome, 0, len(s.tables))
	for _, table := range s.tables {
		loader := NewLoader(s.name, s.fileWriter, s.log)
		loader.skipsJSONFile = fileFormat(table.File) == formatCSV
		outcomes = append(outcomes, s.loadFile(db, loader, table))
	}
	LogRunSummary(s.log, s.name, outcomes)
	return nil
}

// loadFile reads one file, writes its records to the table and its list tables, and says
// what happened.
func (s *Source) loadFile(db *sqlx.DB, loader *Loader, table TopTable) TableOutcome {
	outcome := TableOutcome{Table: table.Name}
	path := filepath.Join(s.dir, table.File)
	var records []map[string]any
	var err error
	switch fileFormat(table.File) {
	case formatJSON:
		records, err = readJSONFile(path)
	case formatCSV:
		records, err = readCSVFile(path, table.Delimiter)
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		s.log.Warn().Str("source", s.name).Str("file", table.File).Str("table", table.Name).
			Msg("local: file not delivered, table not loaded")
		outcome.Status = "not delivered (" + table.File + ")"
	case err != nil:
		s.log.Error().Err(err).Str("source", s.name).Str("file", table.File).Str("table", table.Name).Msg("local: load failed")
		outcome.Status = "failed, see the error above"
	case len(records) == 0:
		s.log.Warn().Str("source", s.name).Str("file", table.File).Str("table", table.Name).Msg("local: file has no records, table not loaded")
		outcome.Status = "not loaded, " + table.File + " has no records"
	default:
		if loadErr := loader.Load(db, table.Name, records, table.Config, false); loadErr != nil {
			s.log.Error().Err(loadErr).Str("source", s.name).Str("file", table.File).Str("table", table.Name).Msg("local: load failed")
			outcome.Status = "failed, see the error above"
		} else {
			outcome.Status = fmt.Sprintf("loaded, %d rows", len(records))
		}
	}
	return outcome
}

// TableOutcome is what happened to one table in a run, for the overview at the end.
type TableOutcome struct {
	Table  string // table name, e.g. sim_contact
	Status string // e.g. "loaded, 120 rows" or "not delivered (patient.csv)"
}

// LogRunSummary logs one overview line for a source: per table whether it was loaded (with
// its number of rows) or not, and why. It names tables and files, never values from the data.
func LogRunSummary(log zerolog.Logger, sourceName string, outcomes []TableOutcome) {
	parts := make([]string, len(outcomes))
	for index, outcome := range outcomes {
		parts[index] = outcome.Table + ": " + outcome.Status
	}
	log.Info().Str("source", sourceName).Msg("overview: " + strings.Join(parts, "; "))
}

// reportUnlistedFiles logs the files in the directory that are not in `tables`, so a user
// sees that they are not loaded.
func (s *Source) reportUnlistedFiles() {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return // loading the listed files reports the problem
	}
	listedFiles := make(map[string]bool, len(s.tables))
	for _, table := range s.tables {
		listedFiles[table.File] = true
	}
	for _, entry := range entries {
		if !entry.IsDir() && !listedFiles[entry.Name()] {
			s.log.Warn().Str("source", s.name).Str("file", entry.Name()).
				Msg("local: file is not in tables and is not loaded; add a table with this file to load it")
		}
	}
}

// readJSONFile reads the records of a JSON file.
func readJSONFile(path string) ([]map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	records, err := parseJSONRecords(data)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", filepath.Base(path), err)
	}
	return records, nil
}

// readCSVFile reads a CSV file (first row = header) into one record per row. Every value
// stays the text that is in the file.
func readCSVFile(path string, delimiter rune) ([]map[string]any, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	reader := csv.NewReader(file)
	reader.Comma = delimiter
	reader.LazyQuotes = true
	lines, err := reader.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", filepath.Base(path), err)
	}
	if len(lines) == 0 {
		return nil, nil
	}

	headers := sanitise(lines[0])
	records := make([]map[string]any, 0, len(lines)-1)
	for _, line := range lines[1:] {
		record := make(map[string]any, len(headers))
		for index, header := range headers {
			if index < len(line) {
				record[header] = line[index]
			}
		}
		records = append(records, record)
	}
	return records, nil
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
func flattenMap(prefix string, src map[string]any, dst map[string]any) {
	for k, v := range src {
		key := k
		if prefix != "" {
			key = prefix + "_" + k
		}
		switch val := v.(type) {
		case map[string]any:
			flattenMap(key, val, dst)
		case []any:
			b, _ := json.Marshal(val)
			dst[key] = string(b)
		default:
			dst[key] = v
		}
	}
}

// asObjectArray returns v as a slice of maps if it is a non-empty JSON array
// whose every element is an object. Returns false for mixed or primitive arrays.
func asObjectArray(v any) ([]map[string]any, bool) {
	arr, ok := v.([]any)
	if !ok || len(arr) == 0 {
		return nil, false
	}
	result := make([]map[string]any, 0, len(arr))
	for _, item := range arr {
		m, ok := item.(map[string]any)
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

func columnSet(rows []map[string]any) []string {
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

func quoted(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, ``) + `"`
}

// constructor builds a local_files source from the registry config.
func constructor(name string, config map[string]any, log zerolog.Logger) (source.Source, error) {
	dir, ok := config["dir"].(string)
	if !ok || dir == "" {
		return nil, fmt.Errorf("local_files source %q: missing or invalid 'dir'", name)
	}
	specs, _ := config["tables"].([]source.TableSpec)
	tables, err := BuildTables(specs, FromFile)
	if err != nil {
		return nil, fmt.Errorf("local_files source %q: %w", name, err)
	}
	return New(name, dir, tables, log), nil
}

func init() {
	source.Register("local_files", constructor)
}
