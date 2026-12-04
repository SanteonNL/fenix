package local

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/SanteonNL/fenix/source"
	"github.com/jmoiron/sqlx"
	"github.com/rs/zerolog"
)

// Loader flattens JSON records and writes them to the staging database.
// Supports full (table recreated each run) and incremental (upsert by PrimaryKeyField) modes.
// Lists named in TableConfig.ListTables become separate list tables, processed recursively.
//
// Every list table gets the key columns of all tables above it. A step in a journey is
// identified by journey id plus step number, so step 1 may occur in every journey, and a
// completion of that step carries both values.
type Loader struct {
	name       string
	fileWriter source.FileWriter
	log        zerolog.Logger
	// skipsJSONFile: write no JSON file next to the CSV (staging.files). Set for a CSV source,
	// which goes 1-to-1 into staging; a JSON copy of its rows adds nothing.
	skipsJSONFile bool
}

// listTable collects the rows of one list table (such as pja_journeys_steps) while the
// records of the table above it are split.
type listTable struct {
	config TableConfig
	rows   []map[string]any
}

// replacedRecords identifies the rows that an incremental load replaces in the list tables
// below the top-level table: every row whose top-level key is one of the reloaded records.
// All list tables carry the top-level key, so one column is enough at every depth.
type replacedRecords struct {
	column string
	keys   []string
}

// NewLoader creates a Loader for the given source name. fileWriter may be nil.
func NewLoader(name string, fileWriter source.FileWriter, log zerolog.Logger) *Loader {
	return &Loader{name: name, fileWriter: fileWriter, log: log}
}

// Load writes records into db using tableConfig to control flattening.
// incremental=true requires tableConfig.PrimaryKeyField; rows are upserted and the table is
// kept across runs. incremental=false drops and recreates the table on every run.
// Lists in tableConfig.ListTables become list tables named <table>_<field>, processed recursively.
func (l *Loader) Load(db *sqlx.DB, table string, records []map[string]any, tableConfig TableConfig, incremental bool) error {
	return l.load(db, table, records, tableConfig, incremental, nil, nil)
}

// load is the recursive implementation. linkColumns are the key columns inherited from the
// tables above, top level first (empty for the top-level table); every record already holds
// their values. replaced is set for list tables below an incrementally loaded table.
func (l *Loader) load(
	db *sqlx.DB,
	table string,
	records []map[string]any,
	tableConfig TableConfig,
	incremental bool,
	linkColumns []string,
	replaced *replacedRecords,
) error {
	keyColumns := tableKeyColumns(linkColumns, tableConfig.PrimaryKeyField)

	// Check keys before touching the database, so a bad batch leaves the table as it was.
	if err := checkPrimaryKeys(table, records, tableConfig, linkColumns, keyColumns); err != nil {
		return err
	}
	l.validateConfig(table, records, tableConfig)

	flatRecords, listTables, unexpectedFields := splitRecords(table, records, tableConfig, linkColumns)
	for _, field := range unexpectedFields {
		l.log.Warn().Str("source", l.name).Str("table", table).Str("list_field", field).
			Msgf("loader: %s is set as a list table, but holds something other than a list of objects in at least one record; kept as JSON text in column %s of %s. Check json_options or the source data",
				table+"_"+field, field, table)
	}
	isFullLoad := !incremental && replaced == nil
	if isFullLoad {
		addEmptyListTables(table, listTables, tableConfig)
	}
	columns := columnSet(flatRecords)
	if len(columns) == 0 {
		columns = emptyTableColumns(linkColumns, tableConfig.PrimaryKeyField)
	}

	mode, err := l.writeTable(db, table, columns, keyColumns, flatRecords, incremental, replaced)
	if err != nil {
		return err
	}
	l.log.Info().Str("source", l.name).Str("table", table).Str("mode", mode).Int("rows", len(flatRecords)).Msg("loader: loaded")

	isTopLevel := len(linkColumns) == 0
	l.writeFiles(table, columns, records, flatRecords, tableConfig, incremental, isTopLevel, replaced != nil)

	if incremental {
		replaced = &replacedRecords{
			column: linkColumnName(table, tableConfig.PrimaryKeyField),
			keys:   recordKeys(records, tableConfig.PrimaryKeyField),
		}
	}
	listLinkColumns := append(slices.Clone(linkColumns), linkColumnName(table, tableConfig.PrimaryKeyField))
	for listTableName, list := range listTables {
		if err := l.load(db, listTableName, list.rows, list.config, false, listLinkColumns, replaced); err != nil {
			l.log.Error().Err(err).Str("table", listTableName).Msg("loader: list table failed")
		}
	}
	return nil
}

// tableKeyColumns returns the primary key columns of a table: the key columns of the tables
// above it plus its own primary key field. Without an own key field the table has no key.
func tableKeyColumns(linkColumns []string, primaryKeyField string) []string {
	if primaryKeyField == "" {
		return nil
	}
	return append(slices.Clone(linkColumns), primaryKeyField)
}

// linkColumnName is the column in a list table that holds the key of the table above it,
// for example pja_journeys_steps_step_nr for the step number of pja_journeys_steps.
func linkColumnName(table, primaryKeyField string) string {
	return table + "_" + primaryKeyField
}

// recordKeys returns the primary key value of every record, as stored in staging.
func recordKeys(records []map[string]any, primaryKeyField string) []string {
	keys := make([]string, 0, len(records))
	for _, record := range records {
		if key, hasValue := primaryKeyText(record[primaryKeyField]); hasValue {
			keys = append(keys, key)
		}
	}
	return keys
}

// splitRecords flattens records into table rows and moves the lists named in Children into
// list tables. Each list row gets the key columns of this table and of all tables above it.
// An empty or null list gives no column: its items, if any, belong in the list table.
// It also returns the list fields that held something other than a list of objects; those
// stay in this table as JSON text, because the config or the source data is not as expected.
func splitRecords(table string, records []map[string]any, tableConfig TableConfig, linkColumns []string) ([]map[string]any, map[string]*listTable, []string) {
	flatRecords := make([]map[string]any, 0, len(records))
	listTables := map[string]*listTable{}
	ownLinkColumn := linkColumnName(table, tableConfig.PrimaryKeyField)
	var unexpectedFields []string

	for _, record := range records {
		flat := make(map[string]any)
		var linkValues map[string]any // computed once per record, only when it has lists
		for field, value := range record {
			listConfig, isListTable := tableConfig.ListTables[field]
			items, isObjectArray := asObjectArray(value)
			switch {
			case isListTable && isObjectArray:
				if linkValues == nil {
					linkValues = recordLinkValues(record, linkColumns, ownLinkColumn, tableConfig.PrimaryKeyField)
				}
				list := listTableFor(listTables, table+"_"+field, listConfig)
				for _, item := range items {
					list.rows = append(list.rows, listRow(item, linkValues))
				}
			case isListTable && isEmptyList(value):
				// No items for this record; the list table holds the items of the others.
			case isListTable:
				// Named as a list table but not a list of objects: keep it as JSON text.
				jsonText, _ := json.Marshal(value)
				flat[field] = string(jsonText)
				if !slices.Contains(unexpectedFields, field) {
					unexpectedFields = append(unexpectedFields, field)
				}
			default:
				flattenValue(field, value, flat)
			}
		}
		flatRecords = append(flatRecords, flat)
	}
	slices.Sort(unexpectedFields)
	return flatRecords, listTables, unexpectedFields
}

// isEmptyList reports whether a value is null or a list without items.
func isEmptyList(value any) bool {
	if value == nil {
		return true
	}
	list, isList := value.([]any)
	return isList && len(list) == 0
}

// addEmptyListTables adds the configured list tables that no record had items for, so that
// a full load still creates them (empty) and removes the rows of an earlier run.
func addEmptyListTables(table string, listTables map[string]*listTable, tableConfig TableConfig) {
	for field, listConfig := range tableConfig.ListTables {
		listTableFor(listTables, table+"_"+field, listConfig)
	}
}

// emptyTableColumns returns the columns of a table without rows: only its key columns, because
// the other columns follow from the data. A later run with rows recreates the table with them.
func emptyTableColumns(linkColumns []string, primaryKeyField string) []string {
	columns := slices.Clone(linkColumns)
	if primaryKeyField != "" {
		columns = append(columns, primaryKeyField)
	}
	return columns
}

// flattenValue stores one field of a record: nested objects become columns with "_"
// separators, other lists become JSON text, and plain values are kept as they are.
func flattenValue(field string, value any, flat map[string]any) {
	switch typedValue := value.(type) {
	case map[string]any:
		flattenMap(field, typedValue, flat)
	case []any:
		jsonText, _ := json.Marshal(typedValue)
		flat[field] = string(jsonText)
	default:
		flat[field] = typedValue
	}
}

// recordLinkValues returns the key values a list row of this record inherits: the values of
// the inherited key columns plus this record's own primary key.
func recordLinkValues(record map[string]any, linkColumns []string, ownLinkColumn, primaryKeyField string) map[string]any {
	linkValues := make(map[string]any, len(linkColumns)+1)
	for _, column := range linkColumns {
		linkValues[column] = record[column]
	}
	linkValues[ownLinkColumn], _ = primaryKeyText(record[primaryKeyField])
	return linkValues
}

// listTableFor returns the list table with the given name, creating it on first use.
func listTableFor(listTables map[string]*listTable, name string, listConfig *TableConfig) *listTable {
	if list, exists := listTables[name]; exists {
		return list
	}
	list := &listTable{}
	if listConfig != nil {
		list.config = *listConfig
	}
	listTables[name] = list
	return list
}

// listRow copies one list item and adds the key values of the records above it.
func listRow(item map[string]any, linkValues map[string]any) map[string]any {
	row := make(map[string]any, len(item)+len(linkValues))
	for field, value := range item {
		row[field] = value
	}
	for column, value := range linkValues {
		row[column] = value
	}
	return row
}

// writeTable creates or updates the table and inserts the rows. It returns the load mode
// for the log. Failing rows are logged; only a failure to create the table is returned.
func (l *Loader) writeTable(
	db *sqlx.DB,
	table string,
	columns, keyColumns []string,
	rows []map[string]any,
	incremental bool,
	replaced *replacedRecords,
) (string, error) {
	switch {
	case incremental:
		if err := loaderEnsure(db, table, columns, keyColumns); err != nil {
			return "", fmt.Errorf("ensure table %s: %w", table, err)
		}
		for _, row := range rows {
			if err := loaderUpsert(db, table, columns, keyColumns, row); err != nil {
				l.log.Error().Err(err).Str("table", table).Msg("loader: upsert failed")
			}
		}
		return "incremental", nil
	case replaced != nil:
		// List table below an incremental load: replace the rows of the reloaded records.
		if err := loaderEnsure(db, table, columns, keyColumns); err != nil {
			return "", fmt.Errorf("ensure list table %s: %w", table, err)
		}
		l.deleteReplacedRows(db, table, replaced)
		l.insertRows(db, table, columns, rows)
		return "replace", nil
	default:
		if err := loaderRecreate(db, table, columns, keyColumns); err != nil {
			return "", fmt.Errorf("recreate table %s: %w", table, err)
		}
		l.insertRows(db, table, columns, rows)
		return "full", nil
	}
}

// deleteReplacedRows removes the rows of the reloaded top-level records from a list table.
func (l *Loader) deleteReplacedRows(db *sqlx.DB, table string, replaced *replacedRecords) {
	deleteQuery := db.Rebind(fmt.Sprintf("DELETE FROM %s WHERE %s = ?", quoted(table), quoted(replaced.column)))
	for _, key := range replaced.keys {
		if _, err := db.Exec(deleteQuery, key); err != nil {
			l.log.Warn().Err(err).Str("table", table).Msg("loader: delete replaced rows failed")
		}
	}
}

// insertRows inserts every row and logs the ones that fail.
func (l *Loader) insertRows(db *sqlx.DB, table string, columns []string, rows []map[string]any) {
	for _, row := range rows {
		if err := loaderWrite(db, table, columns, row); err != nil {
			l.log.Error().Err(err).Str("table", table).Msg("loader: insert failed")
		}
	}
}

// writeFiles writes the optional file output. A top-level table gets a flat CSV and the
// hierarchical JSON, which includes its lists; from a CSV source only the CSV. A list table gets a flat CSV on a full load
// and nothing below an incremental load, where the hierarchical JSON covers it.
func (l *Loader) writeFiles(
	table string,
	columns []string,
	records, flatRecords []map[string]any,
	tableConfig TableConfig,
	incremental, isTopLevel, isBelowIncremental bool,
) {
	if l.fileWriter == nil || len(flatRecords) == 0 || isBelowIncremental {
		return
	}
	if !isTopLevel {
		if err := l.fileWriter.WriteTableFull(table, columns, flatRecords); err != nil {
			l.log.Warn().Err(err).Str("table", table).Msg("loader: list table csv write failed")
		}
		return
	}

	var csvErr, jsonErr error
	switch {
	case incremental:
		csvErr = l.fileWriter.WriteTableAppend(table, columns, flatRecords)
		jsonErr = l.fileWriter.UpsertJSON(table, tableConfig.PrimaryKeyField, records)
	case l.skipsJSONFile:
		csvErr = l.fileWriter.WriteTableFull(table, columns, flatRecords)
	default:
		csvErr = l.fileWriter.WriteTableFull(table, columns, flatRecords)
		jsonErr = l.fileWriter.WriteJSONFull(table, records)
	}
	if csvErr != nil {
		l.log.Warn().Err(csvErr).Str("table", table).Msg("loader: csv write failed")
	}
	if jsonErr != nil {
		l.log.Warn().Err(jsonErr).Str("table", table).Msg("loader: json write failed")
	}
}

// checkPrimaryKeys verifies that every record has a value for each key column and that no
// combination of values occurs twice. Both would otherwise break the table silently: a
// missing key links list rows to nothing, and a duplicate key makes the insert of that row
// fail. For a list table the key columns include the keys of the tables above it, so step 1
// may occur in every journey, but only once per journey.
func checkPrimaryKeys(table string, records []map[string]any, tableConfig TableConfig, linkColumns, keyColumns []string) error {
	if len(keyColumns) == 0 {
		if len(tableConfig.ListTables) > 0 {
			return fmt.Errorf("table %s: list tables are set but primary_key_field is missing", table)
		}
		return nil
	}

	missingCount := 0
	var duplicateKeys []string
	seenKeys := make(map[string]bool, len(records))
	for _, record := range records {
		keyValues, isComplete := recordKeyValues(record, keyColumns)
		if !isComplete {
			missingCount++
			continue
		}
		combinedKey := strings.Join(keyValues, "\x00")
		if seenKeys[combinedKey] {
			duplicateKeys = append(duplicateKeys, formatKey(keyValues))
			continue
		}
		seenKeys[combinedKey] = true
	}
	return primaryKeyError(table, tableConfig.PrimaryKeyField, linkColumns, missingCount, duplicateKeys)
}

// recordKeyValues returns the values of the key columns of one record, and false when one
// of them is missing.
func recordKeyValues(record map[string]any, keyColumns []string) ([]string, bool) {
	keyValues := make([]string, len(keyColumns))
	for index, column := range keyColumns {
		keyValue, hasValue := primaryKeyText(record[column])
		if !hasValue {
			return nil, false
		}
		keyValues[index] = keyValue
	}
	return keyValues, true
}

// formatKey shows a key in an error: the value itself, or (101, 1) for a key of several columns.
func formatKey(keyValues []string) string {
	if len(keyValues) == 1 {
		return keyValues[0]
	}
	return "(" + strings.Join(keyValues, ", ") + ")"
}

// primaryKeyError describes missing and duplicate primary keys in one error, or returns nil.
func primaryKeyError(table, primaryKeyField string, linkColumns []string, missingCount int, duplicateKeys []string) error {
	var problems []string
	if missingCount > 0 {
		problems = append(problems, fmt.Sprintf("%d record(s) without a value", missingCount))
	}
	if len(duplicateKeys) > 0 {
		const maxExamples = 3
		examples := duplicateKeys
		if len(examples) > maxExamples {
			examples = examples[:maxExamples]
		}
		problems = append(problems, fmt.Sprintf("%d duplicate value(s), e.g. %s",
			len(duplicateKeys), strings.Join(examples, ", ")))
	}
	if len(problems) == 0 {
		return nil
	}

	rule := "must be unique and filled in every record"
	if len(linkColumns) > 0 {
		rule = fmt.Sprintf("must be filled in every record and unique per %s", strings.Join(linkColumns, " + "))
	}
	return fmt.Errorf("table %s not loaded: primary key %q %s: %s",
		table, primaryKeyField, rule, strings.Join(problems, "; "))
}

// primaryKeyText returns a primary key value as stored in staging, and false when the
// value is missing (absent, null or empty). The key column and the link value in list
// tables both use this text, so they always match.
func primaryKeyText(value any) (string, bool) {
	text, isPresent := source.StagingText(value)
	return text, isPresent && text != ""
}

// validateConfig checks that configured list fields appear in at least one record.
// Mismatches are logged as warnings so users catch typos without a hard failure.
func (l *Loader) validateConfig(table string, records []map[string]any, cfg TableConfig) {
	if len(records) == 0 {
		return
	}

	// Build a set of all field names across the first few records (sample up to 10).
	sample := records
	if len(sample) > 10 {
		sample = sample[:10]
	}
	present := make(map[string]bool)
	for _, rec := range sample {
		for k := range rec {
			present[k] = true
		}
	}

	for field := range cfg.ListTables {
		if !present[field] {
			l.log.Warn().Str("table", table).Str("list_field", field).
				Msg("loader: list field not found in records — check config spelling")
		}
	}
}

// ── DB helpers ─────────────────────────────────────────────────────────────────

func pkTextType(db *sqlx.DB) string {
	if db.DriverName() == "sqlserver" {
		return "NVARCHAR(450)"
	}
	return "TEXT"
}

func loaderRecreate(db *sqlx.DB, table string, cols []string, keyColumns []string) error {
	_, _ = db.Exec(fmt.Sprintf("DROP TABLE IF EXISTS %s", quoted(table)))
	_, err := db.Exec(fmt.Sprintf("CREATE TABLE %s (%s)", quoted(table), loaderColDefs(db, cols, keyColumns)))
	return err
}

func loaderEnsure(db *sqlx.DB, table string, cols []string, keyColumns []string) error {
	defs := loaderColDefs(db, cols, keyColumns)
	createSQL := fmt.Sprintf("CREATE TABLE %s (%s)", quoted(table), defs)
	if db.DriverName() == "sqlserver" {
		_, err := db.Exec(fmt.Sprintf(`IF OBJECT_ID('%s', 'U') IS NULL %s`,
			strings.ReplaceAll(table, "'", ""), createSQL))
		return err
	}
	_, err := db.Exec(fmt.Sprintf("CREATE TABLE IF NOT EXISTS %s (%s)", quoted(table), defs))
	return err
}

// loaderColDefs returns the column definitions of a staging table. Key columns get a type
// that SQL Server accepts in a key, and together form the PRIMARY KEY.
func loaderColDefs(db *sqlx.DB, cols []string, keyColumns []string) string {
	t := textType(db)
	defs := make([]string, 0, len(cols)+1)
	for _, c := range cols {
		if slices.Contains(keyColumns, c) {
			defs = append(defs, quoted(c)+" "+pkTextType(db)+" NOT NULL")
		} else {
			defs = append(defs, quoted(c)+" "+t)
		}
	}
	if len(keyColumns) > 0 {
		quotedKeyColumns := make([]string, len(keyColumns))
		for index, column := range keyColumns {
			quotedKeyColumns[index] = quoted(column)
		}
		defs = append(defs, "PRIMARY KEY ("+strings.Join(quotedKeyColumns, ", ")+")")
	}
	return strings.Join(defs, ", ")
}

// loaderUpsert replaces the row with the same key, or inserts it when there is none.
func loaderUpsert(db *sqlx.DB, table string, cols []string, keyColumns []string, rec map[string]any) error {
	if keyValues, isComplete := recordKeyValues(rec, keyColumns); len(keyColumns) > 0 && isComplete {
		conditions := make([]string, len(keyColumns))
		arguments := make([]any, len(keyColumns))
		for index, column := range keyColumns {
			conditions[index] = quoted(column) + " = ?"
			arguments[index] = keyValues[index]
		}
		deleteQuery := db.Rebind(fmt.Sprintf("DELETE FROM %s WHERE %s", quoted(table), strings.Join(conditions, " AND ")))
		if _, err := db.Exec(deleteQuery, arguments...); err != nil {
			return fmt.Errorf("delete before upsert: %w", err)
		}
	}
	return loaderWrite(db, table, cols, rec)
}

func loaderWrite(db *sqlx.DB, table string, cols []string, rec map[string]any) error {
	placeholders := make([]string, len(cols))
	vals := make([]any, len(cols))
	quotedCols := make([]string, len(cols))
	for i, c := range cols {
		placeholders[i] = "?"
		quotedCols[i] = quoted(c)
		vals[i] = source.StagingValue(rec[c])
	}
	sql := db.Rebind(fmt.Sprintf("INSERT INTO %s (%s) VALUES (%s)",
		quoted(table),
		strings.Join(quotedCols, ", "),
		strings.Join(placeholders, ", ")))
	_, err := db.Exec(sql, vals...)
	return err
}
