// Package cibg is the source type "cibg": the add-on geneesmiddelen list that the CIBG
// (Farmatec) publishes every month, with per add-on product (Z-indexnummer) the indications
// it may be declared for (IndicatieNr, the Vektis indicatiecode COD646-CIBG).
// FENIX loads the list into staging like any other source and converts it to a FHIR
// CodeSystem with SQL (queries/<source>/conformance/*.sql, see cmd/fenix/sourceconformance.go).
//
//	sources:
//	  cibg:
//	    type: cibg
//	    # url: https://www.farmatec.nl/prijsvorming/add-on-geneesmiddelen-sluismiddelen/actuele-publicaties   # default
//	    # cache_dir: .cache/sources/cibg   # default; downloaded zips are kept here
//
// Farmatec has no fixed download URL: every release lives on its own page. Load reads the
// publications page (url), finds the "Excel-bestand Add-on GS <maand> <jaar>" document and
// compares its release with the one in staging (<source>_release). Only a new release is
// downloaded (once, then kept in cache_dir as addon-gs-<maand>-<jaar>.zip) and loaded: the first sheet of the xlsx goes
// into <source>_addon (columns as in the header: ZindexNr, ArtikelNaam, ..., IndicatieNr,
// IndicatieSoort, Indicatie, VerkorteIndicatie), then <source>_release records release,
// version (yyyy-mm), published date, document page and file name.
//
// When the page cannot be read, the release already in staging is kept (a warning); Load
// fails only when there is nothing in staging yet.
//
// History: <source>_history keeps per release the indications it holds (version, release,
// published, code, display, definition), so the CodeSystem can carry every indication
// ever seen with its validity. Load adds each release that is not in it yet, from:
//   - the current release;
//   - the releases on the "voorgaande publicaties" page next to url (Farmatec keeps the
//     last 12 months online; older ones only on request at the CIBG);
//   - every zip in cache_dir, so the history survives a new staging database, and an
//     older release obtained elsewhere can be added by putting its zip there as
//     addon-gs-<maand>-<jaar>.zip, or, for the older csv datasets ("Dataset Add-on_GS
//     <maand> <jaar>.zip" with indicaties.csv, 2017-2025, kept on the GTL SharePoint), as
//     dataset-gs-<maand>-<jaar>.zip. A month with both uses the Excel release.
//
// Only missing months are downloaded; each zip is downloaded once.
package cibg

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/SanteonNL/fenix/internal/source"
	"github.com/SanteonNL/fenix/internal/source/local"
	"github.com/jmoiron/sqlx"
	"github.com/rs/zerolog"
)

// DefaultURL is Farmatec's page with the current add-on publications.
const DefaultURL = "https://www.farmatec.nl/prijsvorming/add-on-geneesmiddelen-sluismiddelen/actuele-publicaties"

// maxDownloadBytes caps a download and a file unpacked from a zip. A release is a few
// megabytes; anything near the cap is not one, and reading on would only fill memory.
const maxDownloadBytes = 100 << 20

// readLimited reads all of reader, or fails once it holds more than maxDownloadBytes.
func readLimited(reader io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(reader, maxDownloadBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxDownloadBytes {
		return nil, fmt.Errorf("larger than the limit of %d bytes", maxDownloadBytes)
	}
	return data, nil
}

// Release is one monthly add-on publication.
type Release struct {
	Slug      string // document slug, e.g. excel-bestand-add-on-gs-december-2026
	Name      string // e.g. december-2026
	Version   string // yyyy-mm of the G-Standaard month, e.g. 2026-12
	Published string // yyyy-mm-dd of the document page path
	DocURL    string // the document page, which links the zip
	Dataset   bool   // an older "Dataset Add-on_GS" zip with csv files (indicaties.csv), only in the cache
}

// Source loads the latest add-on list into staging when it is newer than the staged one.
type Source struct {
	name     string
	pageURL  string
	cacheDir string
	client   *http.Client
	log      zerolog.Logger
}

// New returns a cibg source. pageURL "" is DefaultURL.
func New(name, pageURL, cacheDir string, log zerolog.Logger) (*Source, error) {
	if pageURL == "" {
		pageURL = DefaultURL
	}
	if cacheDir == "" {
		return nil, fmt.Errorf("cibg source %q: no cache_dir", name)
	}
	return &Source{name: name, pageURL: pageURL, cacheDir: cacheDir,
		client: &http.Client{Timeout: 5 * time.Minute}, log: log}, nil
}

func (s *Source) addonTable() string   { return strings.ToLower(s.name + "_addon") }
func (s *Source) releaseTable() string { return strings.ToLower(s.name + "_release") }

// Load checks the publications page and loads the current release only when staging holds
// another one; it also adds every release missing from the history (see the package doc).
func (s *Source) Load(ctx context.Context, db *sqlx.DB) error {
	staged := s.stagedVersion(db)
	rel, err := s.Latest(ctx)
	if err != nil {
		if staged != "" {
			s.log.Warn().Err(err).Str("source", s.name).Str("staged", staged).
				Msg("cibg: cannot check for a new release, keeping the one in staging")
			s.updateHistory(ctx, db, nil)
			return nil
		}
		return fmt.Errorf("cibg source %q: %w", s.name, err)
	}
	if rel.Version == staged {
		s.log.Info().Str("source", s.name).Str("release", rel.Name).Str("version", rel.Version).
			Msg("cibg: staging is up to date, current release not loaded again")
		s.updateHistory(ctx, db, &rel)
		return nil
	}
	s.log.Info().Str("source", s.name).Str("staged", staged).Str("latest", rel.Version).Msg("cibg: new release, loading")

	rows, sheetFile, err := s.rows(ctx, rel)
	if err != nil {
		return fmt.Errorf("cibg source %q: %w", s.name, err)
	}
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	w.Comma = ';'
	width := len(rows[0])
	for i, r := range rows {
		if i > 0 && blank(r) {
			continue
		}
		rec := make([]string, width)
		for j := 0; j < width && j < len(r); j++ {
			rec[j] = strings.TrimSpace(r[j])
		}
		if err := w.Write(rec); err != nil {
			return err
		}
	}
	w.Flush()

	// Drop the release record first: if loading the table fails, the next Load tries again.
	_, _ = db.Exec(`DROP TABLE IF EXISTS "` + s.releaseTable() + `"`)
	if err := local.New(s.name, "", ';', nil, s.log).LoadCSV(db, &buf, sheetFile, s.addonTable()); err != nil {
		return fmt.Errorf("cibg source %q: %w", s.name, err)
	}
	if err := s.writeRelease(db, rel, sheetFile); err != nil {
		return err
	}
	s.log.Info().Str("source", s.name).Str("table", s.addonTable()).Str("release", rel.Name).
		Str("file", sheetFile).Int("rows", len(rows)-1).Msg("cibg: release loaded")
	if err := s.addToHistory(db, rel, rows); err != nil {
		return fmt.Errorf("cibg source %q: history: %w", s.name, err)
	}
	s.updateHistory(ctx, db, &rel)
	return nil
}

// rows returns the rows of the release's xlsx (from cache or downloaded).
func (s *Source) rows(ctx context.Context, rel Release) ([][]string, string, error) {
	file, zipped, err := s.zip(ctx, rel)
	if err != nil {
		return nil, "", err
	}
	rows, sheetFile, err := tableInZip(zipped)
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", file, err)
	}
	if len(rows) < 2 {
		return nil, "", fmt.Errorf("%s holds no rows", sheetFile)
	}
	return rows, sheetFile, nil
}

// stagedVersion is the version in <source>_release, or "" when staging has no loaded release.
func (s *Source) stagedVersion(db *sqlx.DB) string {
	var n int
	if err := db.Get(&n, `SELECT COUNT(*) FROM "`+s.addonTable()+`"`); err != nil || n == 0 {
		return ""
	}
	var v string
	if err := db.Get(&v, `SELECT version FROM "`+s.releaseTable()+`"`); err != nil {
		return ""
	}
	return v
}

func (s *Source) writeRelease(db *sqlx.DB, rel Release, file string) error {
	table := `"` + s.releaseTable() + `"`
	text := "TEXT"
	if db.DriverName() == "sqlserver" {
		text = "NVARCHAR(4000)"
	}
	_, _ = db.Exec("DROP TABLE IF EXISTS " + table)
	if _, err := db.Exec(fmt.Sprintf("CREATE TABLE %s (release %s, version %s, published %s, url %s, file %s)",
		table, text, text, text, text, text)); err != nil {
		return fmt.Errorf("cibg source %q: %w", s.name, err)
	}
	if _, err := db.Exec(db.Rebind("INSERT INTO "+table+" (release, version, published, url, file) VALUES (?, ?, ?, ?, ?)"),
		rel.Name, rel.Version, rel.Published, rel.DocURL, file); err != nil {
		return fmt.Errorf("cibg source %q: %w", s.name, err)
	}
	return nil
}

var (
	// The Excel document of a release: "excel-bestand-add-on-gs-<maand>-<jaar>", once "addon-gs-<maand>-<jaar>".
	docLink = regexp.MustCompile(`href="([^"]*/documenten/(\d{4})/(\d{2})/(\d{2})/((?:excel-bestand-add-on|add-?on-gs-)[^"/?#]*))"`)
	zipLink = regexp.MustCompile(`href="([^"]*/site/binaries/[^"]+\.zip)"`)
	months  = map[string]string{"januari": "01", "februari": "02", "maart": "03", "april": "04", "mei": "05", "juni": "06",
		"juli": "07", "augustus": "08", "september": "09", "oktober": "10", "november": "11", "december": "12"}
	monthYear = regexp.MustCompile(`(januari|februari|maart|april|mei|juni|juli|augustus|september|oktober|november|december)-(\d{4})`)
)

// Latest reads the publications page and returns the release of its add-on Excel document.
func (s *Source) Latest(ctx context.Context) (Release, error) {
	page, err := s.get(ctx, s.pageURL)
	if err != nil {
		return Release{}, err
	}
	return parseRelease(page, s.pageURL)
}

// parseRelease finds the add-on Excel document on a publications page. When the page links
// several (it should not), the newest G-Standaard month wins.
func parseRelease(page []byte, pageURL string) (Release, error) {
	var best Release
	for _, m := range docLink.FindAllSubmatch(page, -1) {
		slug := string(m[5])
		my := monthYear.FindStringSubmatch(slug)
		if my == nil {
			continue
		}
		rel := Release{Slug: slug, Name: my[1] + "-" + my[2], Version: my[2] + "-" + months[my[1]],
			Published: string(m[2]) + "-" + string(m[3]) + "-" + string(m[4]), DocURL: resolve(pageURL, string(m[1]))}
		if rel.Version > best.Version {
			best = rel
		}
	}
	if best.Slug == "" {
		return Release{}, fmt.Errorf("no 'Excel-bestand Add-on GS <maand>-<jaar>' document found on %s (has the page changed?)", pageURL)
	}
	return best, nil
}

// zip returns the release's zip, from the cache or else downloaded via its document page (then cached).
func (s *Source) zip(ctx context.Context, rel Release) (string, []byte, error) {
	cached := filepath.Join(s.cacheDir, cacheName(rel))
	if data, err := os.ReadFile(cached); err == nil {
		s.log.Debug().Str("file", cached).Msg("cibg: zip from cache")
		return filepath.Base(cached), data, nil
	}
	doc, err := s.get(ctx, rel.DocURL)
	if err != nil {
		return "", nil, err
	}
	m := zipLink.FindSubmatch(doc)
	if m == nil {
		return "", nil, fmt.Errorf("no zip download found on %s", rel.DocURL)
	}
	u := resolve(rel.DocURL, string(m[1]))
	s.log.Info().Str("source", s.name).Str("url", u).Msg("cibg: downloading release")
	data, err := s.get(ctx, u)
	if err != nil {
		return "", nil, err
	}
	if _, _, err := tableInZip(data); err != nil {
		return "", nil, fmt.Errorf("%s: %w", u, err)
	}
	if err := os.MkdirAll(s.cacheDir, 0o755); err != nil {
		return "", nil, err
	}
	tmp := cached + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return "", nil, err
	}
	if err := os.Rename(tmp, cached); err != nil {
		return "", nil, err
	}
	return filepath.Base(u), data, nil
}

func (s *Source) get(ctx context.Context, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "fenix")
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("get %s: %w", u, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("get %s: HTTP %d", u, resp.StatusCode)
	}
	body, err := readLimited(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("get %s: %w", u, err)
	}
	return body, nil
}

func resolve(base, ref string) string {
	b, err := url.Parse(base)
	if err != nil {
		return ref
	}
	r, err := url.Parse(strings.ReplaceAll(ref, "&amp;", "&"))
	if err != nil {
		return ref
	}
	return b.ResolveReference(r).String()
}

// tableInZip returns the rows of the first sheet of the one xlsx in a zip or, in an older
// csv dataset (no xlsx), the indications of its indicaties.csv (see datasetIndications).
func tableInZip(data []byte) ([][]string, string, error) {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, "", fmt.Errorf("not a zip file: %w", err)
	}
	var xlsx []*zip.File
	var indications *zip.File
	for _, f := range z.File {
		if strings.EqualFold(filepath.Ext(f.Name), ".xlsx") {
			xlsx = append(xlsx, f)
		}
		if strings.EqualFold(filepath.Base(f.Name), "indicaties.csv") {
			indications = f
		}
	}
	if len(xlsx) == 0 && indications != nil {
		return datasetIndications(indications)
	}
	if len(xlsx) != 1 {
		return nil, "", fmt.Errorf("expected one xlsx (or an indicaties.csv) in the zip, found %d xlsx", len(xlsx))
	}
	rc, err := xlsx[0].Open()
	if err != nil {
		return nil, "", err
	}
	defer rc.Close()
	book, err := readLimited(rc)
	if err != nil {
		return nil, "", err
	}
	rows, err := FirstSheet(book)
	return rows, filepath.Base(xlsx[0].Name), err
}

// datasetIndications reads the indicaties.csv of an older "Dataset Add-on_GS" zip (2017-2025;
// separator ';', UTF-8) and returns its rows under the column names of the xlsx, so the history
// treats both alike: Indicatie_Id -> IndicatieNr, Indicatie_Kort -> VerkorteIndicatie (absent
// before 2018: then empty) and Indicatie_Omschrijving -> Indicatie.
func datasetIndications(f *zip.File) ([][]string, string, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, "", err
	}
	defer rc.Close()
	data, err := readLimited(rc)
	if err != nil {
		return nil, "", err
	}
	r := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(data, []byte("\xEF\xBB\xBF"))))
	r.Comma = ';'
	r.LazyQuotes = true
	r.FieldsPerRecord = -1
	records, err := r.ReadAll()
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", f.Name, err)
	}
	if len(records) < 2 {
		return nil, "", fmt.Errorf("%s holds no rows", f.Name)
	}
	col := map[string]int{}
	for i, h := range records[0] {
		col[strings.ToLower(strings.TrimSpace(h))] = i
	}
	id, ok1 := col["indicatie_id"]
	text, ok2 := col["indicatie_omschrijving"]
	if !ok1 || !ok2 {
		return nil, "", fmt.Errorf("%s: columns Indicatie_Id and Indicatie_Omschrijving expected, header is %q", f.Name, records[0])
	}
	short, hasShort := col["indicatie_kort"]
	cell := func(r []string, i int) string {
		if i < len(r) {
			return strings.TrimSpace(r[i])
		}
		return ""
	}
	rows := [][]string{{"IndicatieNr", "VerkorteIndicatie", "Indicatie"}}
	for _, rec := range records[1:] {
		s := ""
		if hasShort {
			s = cell(rec, short)
		}
		rows = append(rows, []string{cell(rec, id), s, cell(rec, text)})
	}
	return rows, filepath.Base(f.Name), nil
}

func blank(r []string) bool {
	for _, v := range r {
		if strings.TrimSpace(v) != "" {
			return false
		}
	}
	return true
}

func constructor(name string, config map[string]interface{}, log zerolog.Logger) (source.Source, error) {
	pageURL, _ := config["url"].(string)
	cacheDir, _ := config["cache_dir"].(string)
	return New(name, strings.TrimSpace(pageURL), cacheDir, log)
}

func init() {
	source.Register("cibg", constructor)
}

// cacheName is the release's zip in the cache dir: addon-gs-<maand>-<jaar>.zip, whatever
// Farmatec named the document; dataset-gs-<maand>-<jaar>.zip for an older csv dataset.
func cacheName(rel Release) string {
	if rel.Dataset {
		return "dataset-gs-" + rel.Name + ".zip"
	}
	return "addon-gs-" + rel.Name + ".zip"
}
