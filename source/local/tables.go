package local

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/SanteonNL/fenix/source"
)

// DataOrigin says where the top-level tables of a source get their records from.
type DataOrigin int

const (
	// FromFile: every top-level table names a file (local_files, sftp_files).
	FromFile DataOrigin = iota
	// FromEndpoint: every top-level table names an API endpoint (api).
	FromEndpoint
)

// TopTable is a table filled from a file or an endpoint, with the list tables below it in
// Config. Its records are loaded with Loader.Load(db, Name, records, Config, ...).
type TopTable struct {
	Name      string // table name in the staging database, e.g. pja_journeys
	File      string // file that fills the table (FromFile)
	Endpoint  string // endpoint that fills the table (FromEndpoint)
	Delimiter rune   // column separator of a CSV file (required for CSV, zero otherwise)
	Config    TableConfig
}

// tableNameSeparator separates a table from a list in it: pja_journeys.steps is the list
// "steps" in every record of pja_journeys. In the database it becomes pja_journeys_steps.
const tableNameSeparator = "."

type fileFormatKind int

const (
	formatUnknown fileFormatKind = iota
	formatJSON
	formatCSV
)

// fileFormat returns the format of a file from its extension.
func fileFormat(fileName string) fileFormatKind {
	switch strings.ToLower(filepath.Ext(fileName)) {
	case ".json":
		return formatJSON
	case ".csv":
		return formatCSV
	default:
		return formatUnknown
	}
}

// BuildTables checks the entries of a `tables` block and builds the top-level tables, each
// with the list tables below it. Every problem stops the source at startup with a message
// that names the table and says what to change:
//
//   - a top-level table names exactly one file (FromFile) or endpoint (FromEndpoint), and no
//     two tables use the same one;
//   - a file is .csv or .json; a .csv file needs a delimiter, and only a .csv file has one;
//   - a list table (a name with a dot) has no file, endpoint or delimiter of its own, and the
//     table before the dot is listed with a primary_key; a CSV file has no lists;
//   - a name occurs once, also when only upper and lower case differ (the database does not
//     see the difference).
func BuildTables(specs []source.TableSpec, origin DataOrigin) ([]TopTable, error) {
	if len(specs) == 0 {
		return nil, fmt.Errorf("no tables: list every table to load under tables")
	}

	sortedSpecs := slices.Clone(specs)
	slices.SortFunc(sortedSpecs, func(first, second source.TableSpec) int {
		depthDifference := strings.Count(first.Name, tableNameSeparator) - strings.Count(second.Name, tableNameSeparator)
		if depthDifference != 0 {
			return depthDifference // every table before its lists
		}
		return strings.Compare(first.Name, second.Name)
	})

	builder := tableBuilder{
		origin:      origin,
		configs:     map[string]*TableConfig{},
		formats:     map[string]fileFormatKind{},
		tableBySrc:  map[string]string{},
		listedNames: map[string]string{},
	}
	for _, spec := range sortedSpecs {
		if err := builder.add(spec); err != nil {
			return nil, fmt.Errorf("tables.%s: %w", spec.Name, err)
		}
	}

	tables := make([]TopTable, len(builder.topTables))
	for index, table := range builder.topTables {
		table.Config = *builder.configs[strings.ToLower(table.Name)]
		tables[index] = *table
	}
	return tables, nil
}

// tableBuilder collects the tables of one source while BuildTables checks them.
type tableBuilder struct {
	origin      DataOrigin
	topTables   []*TopTable
	configs     map[string]*TableConfig   // lowercase table name → its config
	formats     map[string]fileFormatKind // lowercase top-level name → format of its file
	tableBySrc  map[string]string         // file or endpoint → table that uses it
	listedNames map[string]string         // lowercase table name → name as written
}

// add checks one entry and adds it as a top-level table or as a list table.
func (builder *tableBuilder) add(spec source.TableSpec) error {
	nameSteps := strings.Split(spec.Name, tableNameSeparator)
	if slices.Contains(nameSteps, "") {
		return fmt.Errorf("empty part in the name; write a list as table.list, for example pja_journeys.steps")
	}
	lowercaseName := strings.ToLower(spec.Name)
	if earlierName, isListed := builder.listedNames[lowercaseName]; isListed {
		return fmt.Errorf("listed twice (also as %s); table names that differ only in upper and lower case are the same table in the database", earlierName)
	}
	builder.listedNames[lowercaseName] = spec.Name

	tableConfig := &TableConfig{PrimaryKeyField: spec.PrimaryKey}
	builder.configs[lowercaseName] = tableConfig
	if len(nameSteps) == 1 {
		return builder.addTopTable(spec)
	}
	return builder.addListTable(spec, nameSteps, tableConfig)
}

// addTopTable checks the file or endpoint of a top-level table.
func (builder *tableBuilder) addTopTable(spec source.TableSpec) error {
	table := &TopTable{Name: spec.Name, File: spec.File, Endpoint: spec.Endpoint}
	var dataSource string
	switch builder.origin {
	case FromFile:
		if spec.Endpoint != "" {
			return fmt.Errorf("endpoint is only for a source of type api; give the file that fills this table instead")
		}
		if spec.File == "" {
			return fmt.Errorf("file is missing: the file in dir that fills this table, for example journeys.json")
		}
		format := fileFormat(spec.File)
		if format == formatUnknown {
			return fmt.Errorf("file %s: only .csv and .json files can be read", spec.File)
		}
		if spec.Delimiter != "" && format != formatCSV {
			return fmt.Errorf("delimiter only applies to a .csv file, and %s is not one", spec.File)
		}
		if format == formatCSV {
			// Required, not defaulted: most of our CSV files use ";", and a wrong guess would
			// load every row as one column without an error.
			if spec.Delimiter == "" {
				return fmt.Errorf("delimiter is missing: the character between the columns of %s, usually \";\"", spec.File)
			}
			if utf8.RuneCountInString(spec.Delimiter) != 1 {
				return fmt.Errorf("delimiter must be one character, for example \";\", got %q", spec.Delimiter)
			}
			table.Delimiter, _ = utf8.DecodeRuneInString(spec.Delimiter)
		}
		builder.formats[strings.ToLower(spec.Name)] = format
		dataSource = "file " + spec.File
	case FromEndpoint:
		if spec.File != "" || spec.Delimiter != "" {
			return fmt.Errorf("file and delimiter are only for a source with files; give the endpoint that fills this table instead")
		}
		if spec.Endpoint == "" {
			return fmt.Errorf("endpoint is missing: the address of the data in the API, for example /v1/alerts")
		}
		dataSource = "endpoint " + spec.Endpoint
	}

	if otherTable, isUsed := builder.tableBySrc[dataSource]; isUsed {
		return fmt.Errorf("%s already fills table %s; one %s fills one table", dataSource, otherTable, strings.Fields(dataSource)[0])
	}
	builder.tableBySrc[dataSource] = spec.Name
	builder.topTables = append(builder.topTables, table)
	return nil
}

// addListTable attaches a list table to the table before the last dot. That table must be
// listed with a primary_key, because the rows of the list table link to it through that key.
func (builder *tableBuilder) addListTable(spec source.TableSpec, nameSteps []string, tableConfig *TableConfig) error {
	parentName := strings.Join(nameSteps[:len(nameSteps)-1], tableNameSeparator)
	listField := nameSteps[len(nameSteps)-1]
	if spec.File != "" || spec.Endpoint != "" || spec.Delimiter != "" {
		return fmt.Errorf("this table is the list %s in every record of %s and gets its data from there; remove file, endpoint and delimiter",
			listField, parentName)
	}
	if builder.formats[strings.ToLower(nameSteps[0])] == formatCSV {
		return fmt.Errorf("%s is a CSV file, and a CSV file has no lists; only a .json file or an endpoint can have list tables", nameSteps[0])
	}
	parentConfig, isListed := builder.configs[strings.ToLower(parentName)]
	if !isListed {
		return fmt.Errorf("also list %s, with a primary_key; this table is the list %s in every record of %s", parentName, listField, parentName)
	}
	if parentConfig.PrimaryKeyField == "" {
		return fmt.Errorf("%s needs a primary_key; the rows of this table link to it through that key", parentName)
	}
	if parentConfig.ListTables == nil {
		parentConfig.ListTables = map[string]*TableConfig{}
	}
	parentConfig.ListTables[listField] = tableConfig
	return nil
}
