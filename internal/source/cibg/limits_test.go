// Tests the size limits on downloads and on the columns of a worksheet.
package cibg

import (
	"archive/zip"
	"bytes"
	"io"
	"strings"
	"testing"
)

type zeroReader struct{}

func (zeroReader) Read(buffer []byte) (int, error) {
	clear(buffer)
	return len(buffer), nil
}

func TestReadLimitedRejectsMoreThanTheLimit(t *testing.T) {
	if _, err := readLimited(io.LimitReader(zeroReader{}, maxDownloadBytes+1)); err == nil {
		t.Error("want an error for a body over the limit")
	}
	data, err := readLimited(strings.NewReader("release"))
	if err != nil || string(data) != "release" {
		t.Errorf("small body: %q, %v", data, err)
	}
}

// bookWithCell builds an xlsx whose only sheet holds one inline string at cellReference.
func bookWithCell(t *testing.T, cellReference string) []byte {
	t.Helper()
	files := []struct{ name, body string }{
		{"xl/workbook.xml", `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="Add-on" sheetId="1" r:id="rId1"/></sheets></workbook>`},
		{"xl/_rels/workbook.xml.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Target="worksheets/sheet1.xml"/></Relationships>`},
		{"xl/worksheets/sheet1.xml", `<worksheet><sheetData><row r="1"><c r="` + cellReference + `" t="inlineStr"><is><t>x</t></is></c></row></sheetData></worksheet>`},
	}
	var buffer bytes.Buffer
	zipWriter := zip.NewWriter(&buffer)
	for _, file := range files {
		writer, err := zipWriter.Create(file.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := writer.Write([]byte(file.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestFirstSheetRejectsACellBeyondTheLastExcelColumn(t *testing.T) {
	rows, err := FirstSheet(bookWithCell(t, "XFD1"))
	if err != nil || len(rows) != 1 || len(rows[0]) != maxColumns || rows[0][maxColumns-1] != "x" {
		t.Fatalf("last column XFD: %d rows, %v", len(rows), err)
	}
	for _, cellReference := range []string{"XFE1", "ZZZZZZZZZZZZZZZZ1"} {
		if _, err := FirstSheet(bookWithCell(t, cellReference)); err == nil {
			t.Errorf("%s: want an error", cellReference)
		}
	}
}
