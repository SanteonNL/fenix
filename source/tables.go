package source

// TableSpec is one entry of a source's `tables` block, as written in the config file.
//
// A name without a dot is a table filled from a file or an endpoint (pja_journeys). A name
// with a dot is a table filled from a list in every record of the table before the dot
// (pja_journeys.steps: the list "steps" in every journey); it has no file or endpoint.
type TableSpec struct {
	Name       string // table name as written, e.g. pja_journeys or pja_journeys.steps
	File       string // file in the source's directory, e.g. journeys.json (file sources)
	Endpoint   string // URL path of the API, e.g. /v1/alerts (api sources)
	Delimiter  string // column separator of a CSV file, e.g. ";"
	PrimaryKey string // field that identifies a record
}
