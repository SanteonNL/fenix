package cibg

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jmoiron/sqlx"
	"github.com/rs/zerolog"
	_ "modernc.org/sqlite"
)

// xlsxBook builds a minimal xlsx whose first sheet (per workbook.xml) is sheet2.xml.
// A cell "" is left out (a gap), "inline:x" is an inline string, "num:x" a number,
// anything else a shared string split over two rich-text runs plus a phonetic run.
func xlsxBook(t *testing.T, rows [][]string) []byte {
	t.Helper()
	var shared []string
	index := map[string]int{}
	var sheet strings.Builder
	sheet.WriteString(`<?xml version="1.0"?><worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`)
	for i, r := range rows {
		fmt.Fprintf(&sheet, `<row r="%d">`, i+1)
		for j, v := range r {
			ref := fmt.Sprintf("%c%d", 'A'+j, i+1)
			switch {
			case v == "":
			case strings.HasPrefix(v, "inline:"):
				fmt.Fprintf(&sheet, `<c r="%s" t="inlineStr"><is><t>%s</t></is></c>`, ref, strings.TrimPrefix(v, "inline:"))
			case strings.HasPrefix(v, "num:"):
				fmt.Fprintf(&sheet, `<c r="%s"><v>%s</v></c>`, ref, strings.TrimPrefix(v, "num:"))
			default:
				k, ok := index[v]
				if !ok {
					k = len(shared)
					index[v] = k
					shared = append(shared, v)
				}
				fmt.Fprintf(&sheet, `<c r="%s" t="s"><v>%d</v></c>`, ref, k)
			}
		}
		sheet.WriteString(`</row>`)
	}
	sheet.WriteString(`</sheetData></worksheet>`)
	var sst strings.Builder
	sst.WriteString(`<?xml version="1.0"?><sst xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main">`)
	for _, s := range shared {
		h := len(s) / 2
		fmt.Fprintf(&sst, `<si><r><t>%s</t></r><r><t>%s</t></r><rPh><t>X</t></rPh></si>`, s[:h], s[h:])
	}
	sst.WriteString(`</sst>`)

	files := []struct{ name, body string }{
		{"xl/workbook.xml", `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets><sheet name="Add-on" sheetId="1" r:id="rId7"/></sheets></workbook>`},
		{"xl/_rels/workbook.xml.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId7" Target="worksheets/sheet2.xml"/></Relationships>`},
		{"xl/worksheets/sheet1.xml", `<worksheet><sheetData><row r="1"><c r="A1" t="inlineStr"><is><t>wrong sheet</t></is></c></row></sheetData></worksheet>`},
		{"xl/worksheets/sheet2.xml", sheet.String()},
		{"xl/sharedStrings.xml", sst.String()},
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range files {
		w, _ := zw.Create(f.name)
		_, _ = w.Write([]byte(f.body))
	}
	_ = zw.Close()
	return buf.Bytes()
}

func zipOf(t *testing.T, name string, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create(name)
	_, _ = w.Write(data)
	_ = zw.Close()
	return buf.Bytes()
}

var header = []string{"ZindexNr", "ArtikelNaam", "IndicatieNr", "IndicatieSoort", "Indicatie", "VerkorteIndicatie"}

func TestFirstSheet(t *testing.T) {
	rows, err := FirstSheet(xlsxBook(t, [][]string{
		header,
		{"17355087", "inline:ABEVMY 25MG/ML", "num:54", "Geregistreerd", "", "RCC (Volw.)"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{header, {"17355087", "ABEVMY 25MG/ML", "54", "Geregistreerd", "", "RCC (Volw.)"}}
	if fmt.Sprintf("%q", rows) != fmt.Sprintf("%q", want) {
		t.Fatalf("got %q\nwant %q", rows, want)
	}
}

func TestParseRelease(t *testing.T) {
	page := []byte(`<a href="/documenten/2026/11/18/dataset-add-on-gs-december-2026">Dataset</a>
		<a href="/documenten/2026/11/18/excel-bestand-add-on-gs-december-2026">Excel-bestand Add-on GS december 2026</a>`)
	rel, err := parseRelease(page, "https://www.farmatec.nl/prijsvorming/x/actuele-publicaties")
	if err != nil {
		t.Fatal(err)
	}
	if rel.Name != "december-2026" || rel.Version != "2026-12" || rel.Published != "2026-11-18" ||
		rel.DocURL != "https://www.farmatec.nl/documenten/2026/11/18/excel-bestand-add-on-gs-december-2026" {
		t.Fatalf("%+v", rel)
	}
	if _, err := parseRelease([]byte(`<a href="/documenten/2026/11/18/dataset-add-on-gs-december-2026">`), "https://x"); err == nil {
		t.Fatal("a page without the Excel document must fail")
	}
}

// Load downloads and loads a new release, skips it when staging holds the same release,
// keeps staging when the page cannot be read, and fails when there is nothing to keep.
func TestLoad(t *testing.T) {
	month := "december-2026"
	pageDown := false
	downloads := 0
	book := xlsxBook(t, [][]string{
		header,
		{"17355087", "ABEVMY", "54", "Geregistreerd", "Niercelkanker, lang.", "RCC (Volw.)"},
		{"17355087", "ABEVMY", "99999999", "Overig", "Overig (Niet nader gespecificeerd).", "Overig"},
		{},
	})
	groupPages := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if pageDown && strings.HasSuffix(p, "-publicaties") {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		switch {
		case p == "/actuele-publicaties":
			fmt.Fprintf(w, `<a href="/documenten/2026/11/18/excel-bestand-add-on-gs-%s">x</a>`, month)
		case p == "/voorgaande-publicaties":
			// Two older months, each through its group page. As on Farmatec: one page singular
			// and labelled with the wrong month, its Excel document named "addon-gs-...".
			fmt.Fprint(w, `<a href="/documenten/2026/10/20/add-on-documenten-november-2026">november</a>
				<a href="/documenten/2026/09/16/add-on-document-november-2026">oktober, labelled november</a>`)
		case p == "/documenten/2026/10/20/add-on-documenten-november-2026":
			groupPages++
			fmt.Fprint(w, `<a href="/documenten/2026/10/20/dataset-add-on-gs-november-2026">Dataset</a>
				<a href="/documenten/2026/10/20/excel-bestand-add-on-gs-november-2026">Excel</a>`)
		case p == "/documenten/2026/09/16/add-on-document-november-2026":
			groupPages++
			fmt.Fprint(w, `<a href="/documenten/2026/09/16/addon-gs-oktober-2026">Excel</a>`)
		case strings.Contains(p, "/excel-bestand-add-on-gs-") || strings.Contains(p, "/addon-gs-"):
			m := p[strings.LastIndex(p, "-gs-")+len("-gs-"):]
			fmt.Fprintf(w, `<a href="/site/binaries/documents/addon_gs-%s.zip">download</a>`, m)
		case strings.HasPrefix(p, "/site/binaries/"):
			downloads++
			m := strings.TrimSuffix(p[strings.LastIndex(p, "addon_gs-")+len("addon_gs-"):], ".zip")
			_, _ = w.Write(zipOf(t, "Addon_GS-"+m+".xlsx", book))
		default:
			http.NotFound(w, r)
		}
	}))
	history := func(db *sqlx.DB) string {
		t.Helper()
		var v []string
		if err := db.Select(&v, `SELECT version || ':' || COUNT(*) FROM cibg_history GROUP BY version ORDER BY version`); err != nil {
			t.Fatal(err)
		}
		return strings.Join(v, " ")
	}
	defer srv.Close()

	cache := t.TempDir()
	db := sqlx.MustOpen("sqlite", filepath.Join(t.TempDir(), "staging.db"))
	defer db.Close()
	s, err := New("cibg", srv.URL+"/actuele-publicaties", cache, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	count := func() (n int) {
		t.Helper()
		if err := db.Get(&n, `SELECT COUNT(*) FROM cibg_addon`); err != nil {
			t.Fatal(err)
		}
		return n
	}

	if err := s.Load(ctx, db); err != nil {
		t.Fatal(err)
	}
	if count() != 2 || downloads != 3 {
		t.Fatalf("first load: %d rows (blank row skipped), %d downloads (december, november, oktober)", count(), downloads)
	}
	if h := history(db); h != "2026-10:2 2026-11:2 2026-12:2" {
		t.Fatalf("history after the first load (current + previous page): %s", h)
	}
	var rel struct{ Release, Version, Published, File string }
	if err := db.Get(&rel, `SELECT release, version, published, file FROM cibg_release`); err != nil {
		t.Fatal(err)
	}
	if rel.Release != "december-2026" || rel.Version != "2026-12" || rel.Published != "2026-11-18" || rel.File != "Addon_GS-december-2026.xlsx" {
		t.Fatalf("release: %+v", rel)
	}
	if _, err := os.Stat(filepath.Join(cache, "addon-gs-december-2026.zip")); err != nil {
		t.Fatal("the zip should be cached")
	}

	// Same release: nothing is loaded (the marker row stays), no month page is read again.
	db.MustExec(`INSERT INTO cibg_addon (ZindexNr) VALUES ('marker')`)
	groupPages = 0
	if err := s.Load(ctx, db); err != nil || count() != 3 || downloads != 3 || groupPages != 0 {
		t.Fatalf("same release must be skipped: %v, %d rows, %d downloads, %d month pages", err, count(), downloads, groupPages)
	}

	// Page down: staging is kept, no error.
	pageDown = true
	if err := s.Load(ctx, db); err != nil || count() != 3 {
		t.Fatalf("page down must keep staging: %v, %d rows", err, count())
	}

	// New release: downloaded and reloaded.
	pageDown, month = false, "januari-2027"
	if err := s.Load(ctx, db); err != nil || count() != 2 || downloads != 4 {
		t.Fatalf("new release: %v, %d rows, %d downloads", err, count(), downloads)
	}
	var v string
	if err := db.Get(&v, `SELECT version FROM cibg_release`); err != nil || v != "2027-01" {
		t.Fatalf("version: %q %v", v, err)
	}
	if h := history(db); h != "2026-10:2 2026-11:2 2026-12:2 2027-01:2" {
		t.Fatalf("history after a new release: %s", h)
	}

	// A new staging database: the history comes back from the cache, nothing is downloaded.
	fresh := sqlx.MustOpen("sqlite", filepath.Join(t.TempDir(), "fresh.db"))
	defer fresh.Close()
	if err := s.Load(ctx, fresh); err != nil || downloads != 4 {
		t.Fatalf("fresh staging: %v, %d downloads", err, downloads)
	}
	if h := history(fresh); h != "2026-10:2 2026-11:2 2026-12:2 2027-01:2" {
		t.Fatalf("history rebuilt from the cache: %s", h)
	}

	// Nothing staged and the page down: an error.
	pageDown = true
	empty := sqlx.MustOpen("sqlite", filepath.Join(t.TempDir(), "empty.db"))
	defer empty.Close()
	if err := s.Load(ctx, empty); err == nil {
		t.Fatal("no release in staging and the page down must fail")
	}
}

// The older csv datasets in the cache (dataset-gs-<maand>-<jaar>.zip, indicaties.csv) go into
// the history like the Excel releases; a month with both uses the Excel release.
func TestDatasetHistory(t *testing.T) {
	cache := t.TempDir()
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(cache, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// 2017: no short text, an extra column, a BOM and a line break inside a quoted text.
	write("dataset-gs-januari-2017.zip", zipOf(t, "indicaties.csv", []byte("\xEF\xBB\xBFIndicatie_Id;Mutatiedatum_Indicatie;Indicatie_Omschrijving\r\n"+
		"1;20161028;\"Actinische keratose,\nvolwassenen.\"\r\n99999999;20161121;\"Overig.\"\r\n")))
	write("dataset-gs-januari-2021.zip", zipOf(t, "indicaties.csv", []byte("Indicatie_Id;Indicatie_Omschrijving;Indicatie_Kort\r\n"+
		"2;\"De behandeling van AK.\";\"AK (Volw.)\"\r\n")))
	// januari 2021 also as Excel release: that one wins.
	write("addon-gs-januari-2021.zip", zipOf(t, "Addon_GS-januari-2021.xlsx", xlsxBook(t, [][]string{
		header,
		{"1", "X", "2", "Geregistreerd", "De behandeling van AK.", "AK, Excel (Volw.)"},
		{"1", "X", "3", "Geregistreerd", "Nog een.", "Kort"},
	})))

	s, err := New("cibg", "http://127.0.0.1:0/no-publications-page", cache, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	if got := s.cachedReleases(); len(got) != 2 || !got[0].Dataset || got[0].Version != "2017-01" || got[1].Dataset || got[1].Version != "2021-01" {
		t.Fatalf("cached releases: %+v", got)
	}
	db := sqlx.MustOpen("sqlite", filepath.Join(t.TempDir(), "staging.db"))
	defer db.Close()
	s.updateHistory(context.Background(), db, nil)

	var rows []string
	if err := db.Select(&rows, `SELECT version || '|' || code || '|' || display || '|' || definition FROM cibg_history ORDER BY version, CAST(code AS INTEGER)`); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"2017-01|1||Actinische keratose,\nvolwassenen.",
		"2017-01|99999999||Overig.",
		"2021-01|2|AK, Excel (Volw.)|De behandeling van AK.",
		"2021-01|3|Kort|Nog een.",
	}
	if strings.Join(rows, "\n#") != strings.Join(want, "\n#") {
		t.Fatalf("history:\n%q\nwant\n%q", rows, want)
	}
}
