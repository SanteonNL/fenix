// Package nza is the source type "nza": code tables of the NZa dbc-pakket
// (Nederlandse Zorgautoriteit), published as zip files on puc.overheid.nl.
// No FHIR server offers these code systems (DBC-diagnoses, zorgtypen,
// zorgactiviteiten), so FENIX loads the tables into staging like any other
// source and converts them to FHIR CodeSystems with SQL
// (queries/<source>/conformance/*.sql, see cmd/fenix/sourceconformance.go).
//
//	sources:
//	  nza:
//	    type: nza
//	    tables:
//	      - table: typeringslijst      # -> staging table nza_typeringslijst
//	        puc: PUC_789350_22         # document identifier on puc.overheid.nl
//	        version: "20250501"        # file version, as in "... v20250501.zip"
//	      - table: zorgactiviteiten
//	        puc: PUC_801981_22
//	        version: "20251001"
//	    # cache_dir: .cache/sources/nza   # default; downloaded zips are kept here
//	    # base_url: https://puc.overheid.nl/PUC/Handlers/DownloadDocument.ashx   # default
//
// Load downloads each pinned zip once (later loads read it from cache_dir),
// refuses a zip whose csv is not the pinned version, decodes the csv
// (Windows-1252, the NZa's encoding, unless it is valid UTF-8) and loads it
// into <source>_<table>. The table <source>_tables records per table the puc,
// version and csv file name, for the SQL that builds the CodeSystems.
//
// Load first compares each table with staging: a table whose puc and version are
// already loaded is not loaded again, so a load only does work after the config
// moves to a new version.
//
// The NZa has no API that announces a new release: to move to a new
// dbc-pakket, change puc and version by hand.
package nza

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/SanteonNL/fenix/internal/source"
	"github.com/SanteonNL/fenix/internal/source/local"
	"github.com/jmoiron/sqlx"
	"github.com/rs/zerolog"
	"golang.org/x/text/encoding/charmap"
)

// DefaultBaseURL is the download handler of puc.overheid.nl.
const DefaultBaseURL = "https://puc.overheid.nl/PUC/Handlers/DownloadDocument.ashx"

// Table is one pinned NZa table.
type Table struct {
	Table   string // staging table suffix: <source>_<table>
	PUC     string // document identifier, e.g. PUC_789350_22
	Version string // file version, e.g. 20250501
}

// Source loads pinned NZa tables into staging.
type Source struct {
	name     string
	tables   []Table
	cacheDir string
	baseURL  string
	client   *http.Client
	log      zerolog.Logger
}

var tableName = regexp.MustCompile(`^[a-z0-9_]+$`)

// New returns an nza source. cacheDir holds the downloaded zips; baseURL "" is DefaultBaseURL.
func New(name string, tables []Table, cacheDir, baseURL string, log zerolog.Logger) (*Source, error) {
	if len(tables) == 0 {
		return nil, fmt.Errorf("nza source %q: no tables configured", name)
	}
	seen := map[string]bool{}
	for _, t := range tables {
		if !tableName.MatchString(t.Table) || t.PUC == "" || t.Version == "" {
			return nil, fmt.Errorf("nza source %q: every table needs table (a-z, 0-9, _), puc and version; got %+v", name, t)
		}
		if seen[t.Table] {
			return nil, fmt.Errorf("nza source %q: table %q is configured twice", name, t.Table)
		}
		seen[t.Table] = true
	}
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	if cacheDir == "" {
		return nil, fmt.Errorf("nza source %q: no cache_dir", name)
	}
	return &Source{name: name, tables: tables, cacheDir: cacheDir, baseURL: baseURL,
		client: &http.Client{Timeout: 5 * time.Minute}, log: log}, nil
}

// Load loads every table whose puc and version differ from what staging holds (per
// <source>_tables) and then rewrites the <source>_tables overview. A table already
// staged at the configured version is left as is. A table that fails is logged and
// skipped (and left out of the overview); Load fails only when none is loaded.
func (s *Source) Load(ctx context.Context, db *sqlx.DB) error {
	csvLoader := local.New(s.name, "", ';', nil, s.log)
	staged := s.staged(db)
	var loaded [][]string
	for _, t := range s.tables {
		table := strings.ToLower(s.name + "_" + t.Table)
		if prev, ok := staged[t.Table]; ok && prev[1] == t.PUC && prev[2] == t.Version && hasRows(db, table) {
			loaded = append(loaded, prev)
			s.log.Info().Str("source", s.name).Str("table", table).Str("version", t.Version).
				Msg("nza: table is up to date in staging, not loaded again")
			continue
		}
		if prev, ok := staged[t.Table]; ok {
			s.log.Info().Str("source", s.name).Str("table", table).Str("staged", prev[2]).Str("configured", t.Version).
				Msg("nza: new version, loading")
		}
		file, data, err := s.csv(ctx, t)
		if err == nil {
			err = csvLoader.LoadCSV(db, bytes.NewReader(data), file, table)
		}
		if err != nil {
			s.log.Error().Err(err).Str("source", s.name).Str("table", table).Str("puc", t.PUC).Msg("nza: table not loaded")
			continue
		}
		loaded = append(loaded, []string{t.Table, t.PUC, t.Version, file})
		s.log.Info().Str("source", s.name).Str("table", table).Str("puc", t.PUC).Str("version", t.Version).
			Str("file", file).Msg("nza: table loaded")
	}
	if len(loaded) == 0 {
		return fmt.Errorf("nza source %q: no table loaded", s.name)
	}
	return s.writeOverview(db, loaded)
}

// staged returns the <source>_tables rows of the previous load: table -> [table_name, puc, version, file].
func (s *Source) staged(db *sqlx.DB) map[string][]string {
	out := map[string][]string{}
	rows, err := db.Queryx(`SELECT table_name, puc, version, file FROM "` + strings.ToLower(s.name+"_tables") + `"`)
	if err != nil {
		return out // first load
	}
	defer rows.Close()
	for rows.Next() {
		var t, p, v, f string
		if rows.Scan(&t, &p, &v, &f) == nil {
			out[t] = []string{t, p, v, f}
		}
	}
	return out
}

// hasRows reports whether table exists and is not empty.
func hasRows(db *sqlx.DB, table string) bool {
	var n int
	return db.Get(&n, `SELECT COUNT(*) FROM "`+table+`"`) == nil && n > 0
}

// writeOverview (re)creates <source>_tables: table_name, puc, version, file.
func (s *Source) writeOverview(db *sqlx.DB, rows [][]string) error {
	table := `"` + strings.ToLower(s.name+"_tables") + `"`
	text := "TEXT"
	if db.DriverName() == "sqlserver" {
		text = "NVARCHAR(4000)"
	}
	_, _ = db.Exec("DROP TABLE IF EXISTS " + table)
	if _, err := db.Exec(fmt.Sprintf("CREATE TABLE %s (table_name %s, puc %s, version %s, file %s)", table, text, text, text, text)); err != nil {
		return fmt.Errorf("nza source %q: %w", s.name, err)
	}
	for _, r := range rows {
		if _, err := db.Exec(db.Rebind("INSERT INTO "+table+" (table_name, puc, version, file) VALUES (?, ?, ?, ?)"),
			r[0], r[1], r[2], r[3]); err != nil {
			return fmt.Errorf("nza source %q: %w", s.name, err)
		}
	}
	return nil
}

// csv returns the name and UTF-8 content of the csv in the pinned zip of t.
func (s *Source) csv(ctx context.Context, t Table) (string, []byte, error) {
	zipped, err := s.zip(ctx, t)
	if err != nil {
		return "", nil, err
	}
	name, data, err := csvInZip(zipped, t)
	if err != nil {
		return "", nil, err
	}
	return name, toUTF8(data), nil
}

// zip returns the pinned zip of t, from the cache or else downloaded (and then cached).
func (s *Source) zip(ctx context.Context, t Table) ([]byte, error) {
	cached := filepath.Join(s.cacheDir, fmt.Sprintf("%s-v%s.zip", t.PUC, t.Version))
	if data, err := os.ReadFile(cached); err == nil {
		s.log.Debug().Str("file", cached).Msg("nza: zip from cache")
		return data, nil
	}
	u := s.baseURL + "?" + url.Values{"identifier": {t.PUC}, "versienummer": {"1"}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "fenix")
	s.log.Info().Str("source", s.name).Str("url", u).Msg("nza: downloading table")
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", t.PUC, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download %s: HTTP %d", t.PUC, resp.StatusCode)
	}
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("download %s: %w", t.PUC, err)
	}
	// Only a zip that holds the pinned version is cached.
	if _, _, err := csvInZip(data, t); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(s.cacheDir, 0o755); err != nil {
		return nil, err
	}
	tmp := cached + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return nil, err
	}
	if err := os.Rename(tmp, cached); err != nil {
		return nil, err
	}
	return data, nil
}

// csvInZip returns the one csv of a zip, which must be the pinned version ("... v<version>.csv").
func csvInZip(data []byte, t Table) (string, []byte, error) {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", nil, fmt.Errorf("%s is not a zip file: %w", t.PUC, err)
	}
	var csvs []*zip.File
	for _, f := range z.File {
		if strings.EqualFold(filepath.Ext(f.Name), ".csv") {
			csvs = append(csvs, f)
		}
	}
	if len(csvs) != 1 {
		return "", nil, fmt.Errorf("%s: expected one csv in the zip, found %d", t.PUC, len(csvs))
	}
	f := csvs[0]
	if !strings.Contains(f.Name, "v"+t.Version) {
		return "", nil, fmt.Errorf("%s holds %q, not version v%s (a newer release? update puc and version)", t.PUC, f.Name, t.Version)
	}
	rc, err := f.Open()
	if err != nil {
		return "", nil, err
	}
	defer rc.Close()
	out, err := io.ReadAll(rc)
	return filepath.Base(f.Name), out, err
}

// toUTF8 returns data as UTF-8 without BOM: as is when it is valid UTF-8, else decoded as Windows-1252.
func toUTF8(data []byte) []byte {
	data = bytes.TrimPrefix(data, []byte("\xEF\xBB\xBF"))
	if utf8.Valid(data) {
		return data
	}
	out, err := charmap.Windows1252.NewDecoder().Bytes(data)
	if err != nil {
		return data
	}
	return out
}

func constructor(name string, config map[string]interface{}, log zerolog.Logger) (source.Source, error) {
	var tables []Table
	raw, _ := config["tables"].([]interface{})
	for _, r := range raw {
		m, _ := r.(map[string]interface{})
		str := func(k string) string { v, _ := m[k].(string); return strings.TrimSpace(v) }
		tables = append(tables, Table{Table: strings.ToLower(str("table")), PUC: str("puc"), Version: str("version")})
	}
	cacheDir, _ := config["cache_dir"].(string)
	baseURL, _ := config["base_url"].(string)
	return New(name, tables, cacheDir, baseURL, log)
}

func init() {
	source.Register("nza", constructor)
}
