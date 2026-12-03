package conformance

// HipsETL csv formats of a FHIR CodeSystem or ValueSet, so code tables that FENIX builds
// (e.g. queries/<source>/conformance/*.sql) can go to the HipsETL repository as they are:
//
//   - valuesets/valueset_<name>.csv, the flat format the HipsETL datasetGenerator reads:
//     valueset_name;system;code;display;definition;ordinalValue;version;conceptOrder
//     From a CodeSystem: every concept (nested concepts included), system = its url.
//     From a ValueSet: the concepts of compose.include, or else of expansion.contains.
//   - codesystems/<name>.csv, the HipsETL R4csv format of a CodeSystem (CodeSystem.id;
//     CodeSystem.url;...;CodeSystem.concept.designation.value): one row per concept and
//     designation, a concept without designation on one row.
//
// Both: UTF-8 without BOM, separator ';', CRLF line ends, white space in a value trimmed and
// every run of it (line breaks included) one space. <name> is the resource's name, else its id.

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// HipsValueSetHeader are the columns of a HipsETL valueset csv.
var HipsValueSetHeader = []string{"valueset_name", "system", "code", "display", "definition", "ordinalValue", "version", "conceptOrder"}

// HipsCodeSystemHeader are the columns of a HipsETL R4csv CodeSystem.
var HipsCodeSystemHeader = []string{"CodeSystem.id", "CodeSystem.url", "CodeSystem.identifier.system", "CodeSystem.identifier.value",
	"CodeSystem.version", "CodeSystem.name", "CodeSystem.status", "CodeSystem.content", "CodeSystem.count",
	"CodeSystem.resource_effectivePeriod.start", "CodeSystem.concept.code", "CodeSystem.concept.display",
	"CodeSystem.concept.definition", "CodeSystem.concept.property.status", "CodeSystem.concept.designation.language",
	"CodeSystem.concept.designation.use.system", "CodeSystem.concept.designation.use.code",
	"CodeSystem.concept.designation.use.display", "CodeSystem.concept.designation.value"}

// HipsFile is one csv file for HipsETL.
type HipsFile struct {
	Path string // e.g. valuesets/valueset_NzaZorgtype.csv or codesystems/NzaZorgtype.csv
	Data []byte
	Rows int // data rows, without the header
}

type hipsCoding struct {
	System, Code, Display string
}

type hipsDesignation struct {
	Language string     `json:"language"`
	Use      hipsCoding `json:"use"`
	Value    string     `json:"value"`
}

type hipsExtension struct {
	URL          string   `json:"url"`
	ValueDecimal *float64 `json:"valueDecimal"`
	ValueInteger *int     `json:"valueInteger"`
	ValueString  string   `json:"valueString"`
}

type hipsProperty struct {
	Code         string   `json:"code"`
	ValueCode    string   `json:"valueCode"`
	ValueString  string   `json:"valueString"`
	ValueDecimal *float64 `json:"valueDecimal"`
	ValueInteger *int     `json:"valueInteger"`
}

type hipsConcept struct {
	Code        string            `json:"code"`
	Display     string            `json:"display"`
	Definition  string            `json:"definition"`
	Designation []hipsDesignation `json:"designation"`
	Property    []hipsProperty    `json:"property"`
	Extension   []hipsExtension   `json:"extension"`
	Concept     []hipsConcept     `json:"concept"`  // CodeSystem: nested concepts
	Contains    []hipsConcept     `json:"contains"` // ValueSet expansion: nested items
	System      string            `json:"system"`   // ValueSet expansion item
	Version     string            `json:"version"`  // ValueSet expansion item
}

type hipsResource struct {
	ResourceType string `json:"resourceType"`
	ID           string `json:"id"`
	URL          string `json:"url"`
	Identifier   []struct {
		System string `json:"system"`
		Value  string `json:"value"`
	} `json:"identifier"`
	Version string        `json:"version"`
	Name    string        `json:"name"`
	Status  string        `json:"status"`
	Content string        `json:"content"`
	Count   *int          `json:"count"`
	Date    string        `json:"date"`
	Concept []hipsConcept `json:"concept"`
	Compose struct {
		Include []struct {
			System  string        `json:"system"`
			Version string        `json:"version"`
			Concept []hipsConcept `json:"concept"`
		} `json:"include"`
	} `json:"compose"`
	Expansion struct {
		Contains []hipsConcept `json:"contains"`
	} `json:"expansion"`
}

// HipsCSV returns the HipsETL files of a CodeSystem (a valueset and a codesystem csv) or of a
// ValueSet (a valueset csv); none for another resource type. A ValueSet that lists no concepts
// (only whole code systems or filters) and has no expansion gives an error.
func HipsCSV(raw []byte) ([]HipsFile, error) {
	var r hipsResource
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, err
	}
	name := r.Name
	if name == "" {
		name = r.ID
	}
	switch r.ResourceType {
	case "CodeSystem":
		var concepts []hipsConcept
		flattenHips(r.Concept, func(c hipsConcept) []hipsConcept { return c.Concept }, &concepts)
		vs := [][]string{}
		for i, c := range concepts {
			vs = append(vs, []string{name, r.URL, c.Code, c.Display, c.Definition, ordinalValue(c), r.Version, strconv.Itoa(i + 1)})
		}
		vsFile, err := hipsFile("valuesets/valueset_"+name+".csv", HipsValueSetHeader, vs)
		if err != nil {
			return nil, err
		}
		csFile, err := hipsFile("codesystems/"+name+".csv", HipsCodeSystemHeader, codeSystemRows(r, name, concepts))
		if err != nil {
			return nil, err
		}
		return []HipsFile{vsFile, csFile}, nil
	case "ValueSet":
		var rows [][]string
		for _, inc := range r.Compose.Include {
			for _, c := range inc.Concept {
				rows = append(rows, []string{name, inc.System, c.Code, c.Display, extensionText(c, "descriptionValue"),
					ordinalValue(c), firstNonEmpty(inc.Version, r.Version), extensionText(c, "conceptOrder", "ordinalPosition")})
			}
		}
		if len(rows) == 0 {
			var items []hipsConcept
			flattenHips(r.Expansion.Contains, func(c hipsConcept) []hipsConcept { return c.Contains }, &items)
			for _, c := range items {
				if c.Code != "" {
					rows = append(rows, []string{name, c.System, c.Code, c.Display, "", ordinalValue(c), firstNonEmpty(c.Version, r.Version), ""})
				}
			}
		}
		if len(rows) == 0 {
			return nil, fmt.Errorf("ValueSet %s lists no concepts and has no expansion", name)
		}
		for i := range rows {
			if rows[i][7] == "" {
				rows[i][7] = strconv.Itoa(i + 1)
			}
		}
		f, err := hipsFile("valuesets/valueset_"+name+".csv", HipsValueSetHeader, rows)
		if err != nil {
			return nil, err
		}
		return []HipsFile{f}, nil
	}
	return nil, nil
}

// HipsValueSetFile writes rows as valuesets/valueset_<name>.csv in the HipsETL valueset format:
// for a valueset that a source builds directly in that format (queries/<source>/valueset/<name>.sql),
// where the generic export of its CodeSystem would differ in name or code format. Each row holds
// the columns of HipsValueSetHeader, in order.
func HipsValueSetFile(name string, rows [][]string) (HipsFile, error) {
	for i, r := range rows {
		if len(r) != len(HipsValueSetHeader) {
			return HipsFile{}, fmt.Errorf("valueset %s row %d: %d columns, want %d (%s)",
				name, i+1, len(r), len(HipsValueSetHeader), strings.Join(HipsValueSetHeader, ";"))
		}
	}
	return hipsFile("valuesets/valueset_"+name+".csv", HipsValueSetHeader, rows)
}

// HipsInfoFile writes rows as info/<name>.csv in the csv style of the other HipsETL files, with
// the given header: for information that goes with a code table but is no valueset, e.g. the
// add-on medicines per CIBG indication (queries/<source>/info/<name>.sql).
func HipsInfoFile(name string, header []string, rows [][]string) (HipsFile, error) {
	for i, r := range rows {
		if len(r) != len(header) {
			return HipsFile{}, fmt.Errorf("info %s row %d: %d columns, want %d", name, i+1, len(r), len(header))
		}
	}
	return hipsFile("info/"+name+".csv", header, rows)
}

// codeSystemRows are the R4csv rows: one per concept and designation.
func codeSystemRows(r hipsResource, name string, concepts []hipsConcept) [][]string {
	idSystem, idValue := "", ""
	if len(r.Identifier) > 0 {
		idSystem, idValue = r.Identifier[0].System, r.Identifier[0].Value
	}
	count := ""
	if r.Count != nil {
		count = strconv.Itoa(*r.Count)
	}
	var rows [][]string
	for _, c := range concepts {
		status := ""
		for _, p := range c.Property {
			if p.Code == "status" {
				status = firstNonEmpty(p.ValueCode, p.ValueString)
			}
		}
		head := []string{r.ID, r.URL, idSystem, idValue, r.Version, name, r.Status, r.Content, count, r.Date,
			c.Code, c.Display, c.Definition, status}
		if len(c.Designation) == 0 {
			rows = append(rows, append(append([]string{}, head...), "", "", "", "", ""))
		}
		for _, d := range c.Designation {
			rows = append(rows, append(append([]string{}, head...), d.Language, d.Use.System, d.Use.Code, d.Use.Display, d.Value))
		}
	}
	return rows
}

func flattenHips(in []hipsConcept, children func(hipsConcept) []hipsConcept, out *[]hipsConcept) {
	for _, c := range in {
		*out = append(*out, c)
		flattenHips(children(c), children, out)
	}
}

// ordinalValue is the concept's ordinal: the extension .../ordinalValue (or itemWeight), or the
// property ordinalValue / itemWeight.
func ordinalValue(c hipsConcept) string {
	if v := extensionText(c, "ordinalValue", "itemWeight"); v != "" {
		return v
	}
	for _, p := range c.Property {
		if p.Code == "ordinalValue" || p.Code == "itemWeight" {
			switch {
			case p.ValueDecimal != nil:
				return strconv.FormatFloat(*p.ValueDecimal, 'f', -1, 64)
			case p.ValueInteger != nil:
				return strconv.Itoa(*p.ValueInteger)
			default:
				return firstNonEmpty(p.ValueCode, p.ValueString)
			}
		}
	}
	return ""
}

// extensionText is the value of the concept's first extension whose url ends in one of the names.
func extensionText(c hipsConcept, names ...string) string {
	for _, e := range c.Extension {
		for _, n := range names {
			if !strings.HasSuffix(e.URL, n) {
				continue
			}
			switch {
			case e.ValueDecimal != nil:
				return strconv.FormatFloat(*e.ValueDecimal, 'f', -1, 64)
			case e.ValueInteger != nil:
				return strconv.Itoa(*e.ValueInteger)
			default:
				return e.ValueString
			}
		}
	}
	return ""
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

func hipsFile(path string, header []string, rows [][]string) (HipsFile, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	w.Comma = ';'
	w.UseCRLF = true
	_ = w.Write(header)
	for _, r := range rows {
		rec := make([]string, len(r))
		for i, v := range r {
			rec[i] = strings.Join(strings.Fields(v), " ")
		}
		_ = w.Write(rec)
	}
	w.Flush()
	return HipsFile{Path: path, Data: buf.Bytes(), Rows: len(rows)}, w.Error()
}
