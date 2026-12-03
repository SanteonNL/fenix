package cibg

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"
)

// maxColumns is the number of columns an Excel worksheet can have (A to XFD).
// A cell beyond it means a broken or hostile file, not a wider sheet.
const maxColumns = 16384

// FirstSheet returns the cell values of the first worksheet of an xlsx workbook, row by row
// (a missing cell is ""). Only what a plain data export needs: shared, inline and literal
// strings and numbers as written; no formulas, dates or styles.
func FirstSheet(book []byte) ([][]string, error) {
	z, err := zip.NewReader(bytes.NewReader(book), int64(len(book)))
	if err != nil {
		return nil, fmt.Errorf("not an xlsx file: %w", err)
	}
	files := map[string]*zip.File{}
	for _, f := range z.File {
		files[f.Name] = f
	}
	var shared []string
	if f, ok := files["xl/sharedStrings.xml"]; ok {
		if shared, err = readSharedStrings(f); err != nil {
			return nil, err
		}
	}
	sheet := firstSheetName(files)
	if sheet == "" {
		return nil, fmt.Errorf("the xlsx has no worksheet")
	}
	return readSheet(files[sheet], shared)
}

// firstSheetName is the worksheet the workbook lists first, else the first by name.
func firstSheetName(files map[string]*zip.File) string {
	if wb, ok := files["xl/workbook.xml"]; ok {
		var book struct {
			Sheets []struct {
				RID string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
			} `xml:"sheets>sheet"`
		}
		var rels struct {
			Rel []struct {
				ID     string `xml:"Id,attr"`
				Target string `xml:"Target,attr"`
			} `xml:"Relationship"`
		}
		if decodeFile(wb, &book) == nil && len(book.Sheets) > 0 {
			if rf, ok := files["xl/_rels/workbook.xml.rels"]; ok && decodeFile(rf, &rels) == nil {
				for _, r := range rels.Rel {
					if r.ID == book.Sheets[0].RID {
						target := strings.TrimPrefix(r.Target, "/")
						if !strings.HasPrefix(target, "xl/") {
							target = path.Join("xl", target)
						}
						if _, ok := files[target]; ok {
							return target
						}
					}
				}
			}
		}
	}
	var sheets []string
	for name := range files {
		if strings.HasPrefix(name, "xl/worksheets/") && strings.HasSuffix(name, ".xml") {
			sheets = append(sheets, name)
		}
	}
	sort.Strings(sheets)
	if len(sheets) == 0 {
		return ""
	}
	return sheets[0]
}

func decodeFile(f *zip.File, v any) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	return xml.NewDecoder(rc).Decode(v)
}

// readSharedStrings returns the text of every <si>: all its <t> runs, without phonetic runs.
func readSharedStrings(f *zip.File) ([]string, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	d := xml.NewDecoder(rc)
	var (
		out      []string
		cur      strings.Builder
		inSI     bool
		inT      bool
		phonetic int
	)
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("sharedStrings.xml: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "si":
				inSI = true
				cur.Reset()
			case "rPh":
				phonetic++
			case "t":
				inT = inSI && phonetic == 0
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "si":
				out = append(out, cur.String())
				inSI = false
			case "rPh":
				phonetic--
			case "t":
				inT = false
			}
		case xml.CharData:
			if inT {
				cur.Write(t)
			}
		}
	}
}

func readSheet(f *zip.File, shared []string) ([][]string, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	d := xml.NewDecoder(rc)
	var (
		rows     [][]string
		row      []string
		inRow    bool
		col      int
		cellType string
		val      strings.Builder
		inVal    bool
	)
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return rows, nil
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.Name, err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "row":
				inRow, row, col = true, nil, 0
			case "c":
				cellType = ""
				ref := ""
				for _, a := range t.Attr {
					switch a.Name.Local {
					case "t":
						cellType = a.Value
					case "r":
						ref = a.Value
					}
				}
				if i, ok := columnIndex(ref); ok {
					col = i
				}
				val.Reset()
			case "v", "t":
				inVal = inRow
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "v", "t":
				inVal = false
			case "c":
				v := val.String()
				if cellType == "s" {
					var i int
					if _, err := fmt.Sscan(v, &i); err != nil || i < 0 || i >= len(shared) {
						return nil, fmt.Errorf("%s: bad shared string index %q", f.Name, v)
					}
					v = shared[i]
				}
				if col >= maxColumns {
					return nil, fmt.Errorf("%s: cell beyond column %d, the Excel maximum", f.Name, maxColumns)
				}
				for len(row) <= col {
					row = append(row, "")
				}
				row[col] = v
				col++
			case "row":
				rows = append(rows, row)
				inRow = false
			}
		case xml.CharData:
			if inVal {
				val.Write(t)
			}
		}
	}
}

// columnIndex returns the 0-based column of a cell reference such as "K12".
func columnIndex(ref string) (int, bool) {
	n := 0
	i := 0
	for ; i < len(ref) && ref[i] >= 'A' && ref[i] <= 'Z'; i++ {
		n = n*26 + int(ref[i]-'A'+1)
		if n > maxColumns {
			return maxColumns, true // stops the count before it overflows; FirstSheet rejects the cell
		}
	}
	if i == 0 {
		return 0, false
	}
	return n - 1, true
}
