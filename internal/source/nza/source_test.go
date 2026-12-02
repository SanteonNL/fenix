package nza

import (
	"archive/zip"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/jmoiron/sqlx"
	"github.com/rs/zerolog"
	"golang.org/x/text/encoding/charmap"
	_ "modernc.org/sqlite"
)

// zipWith returns a zip holding one csv, encoded as Windows-1252 like the NZa does.
func zipWith(t *testing.T, name, csv string) []byte {
	t.Helper()
	enc, err := charmap.Windows1252.NewEncoder().String(csv)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create(name)
	_, _ = w.Write([]byte(enc))
	_ = zw.Close()
	return buf.Bytes()
}

const zaCSV = "Zorgactiviteit_code;Zorgactiviteit_omschrijving;Indicatie_add-on;Ingangsdatum;Einddatum\n" +
	"038853;Coloscopie, inclusief één of meer biopten;;20020401;\n" +
	"010005;1E CONSULT AAN HUIS PATIENT;;20020401;20061231\n"

func TestLoad(t *testing.T) {
	served := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served++
		switch r.URL.Query().Get("identifier") {
		case "PUC_1":
			_, _ = w.Write(zipWith(t, "20260101 Zorgactiviteiten Tabel v20251001.csv", zaCSV))
		case "PUC_2": // a newer release than pinned
			_, _ = w.Write(zipWith(t, "20270101 Elektronische Typeringslijst v20260501.csv", "a;b\n1;2\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cache := t.TempDir()
	db := sqlx.MustOpen("sqlite", filepath.Join(t.TempDir(), "staging.db"))
	defer db.Close()
	s, err := New("nza", []Table{
		{Table: "zorgactiviteiten", PUC: "PUC_1", Version: "20251001"},
		{Table: "typeringslijst", PUC: "PUC_2", Version: "20250501"},
	}, cache, srv.URL, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Load(context.Background(), db); err != nil {
		t.Fatalf("one table loads, so Load succeeds: %v", err)
	}

	var display string
	if err := db.Get(&display, `SELECT Zorgactiviteit_omschrijving FROM nza_zorgactiviteiten WHERE Zorgactiviteit_code = '038853'`); err != nil {
		t.Fatal(err)
	}
	if display != "Coloscopie, inclusief één of meer biopten" {
		t.Fatalf("Windows-1252 should be decoded, got %q", display)
	}
	var addOn int
	if err := db.Get(&addOn, `SELECT COUNT("Indicatie_add-on") FROM nza_zorgactiviteiten`); err != nil {
		t.Fatalf("a column name with '-' must load: %v", err)
	}
	var rows []struct{ TableName, PUC, Version, File string }
	if err := db.Select(&rows, `SELECT table_name AS tablename, puc, version, file FROM nza_tables`); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Version != "20251001" || rows[0].File != "20260101 Zorgactiviteiten Tabel v20251001.csv" {
		t.Fatalf("only the loaded table is in the overview: %+v", rows)
	}

	// The pinned zip is cached, the wrong version is not: a second load downloads only PUC_2 again.
	if _, err := os.Stat(filepath.Join(cache, "PUC_1-v20251001.zip")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(cache, "PUC_2-v20250501.zip")); err == nil {
		t.Fatal("a zip with another version must not be cached")
	}
	served = 0
	_ = s.Load(context.Background(), db)
	if served != 1 {
		t.Fatalf("expected one download (PUC_2), got %d", served)
	}
}

// A table already in staging at the configured puc and version is not loaded again; a new
// version in the config is.
func TestLoadSkipsStagedVersion(t *testing.T) {
	versions := map[string]string{"PUC_1": "20251001", "PUC_3": "20260101"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.URL.Query().Get("identifier")
		_, _ = w.Write(zipWith(t, "Zorgactiviteiten Tabel v"+versions[id]+".csv", zaCSV))
	}))
	defer srv.Close()
	db := sqlx.MustOpen("sqlite", filepath.Join(t.TempDir(), "staging.db"))
	defer db.Close()
	load := func(puc, version string) {
		t.Helper()
		s, err := New("nza", []Table{{Table: "zorgactiviteiten", PUC: puc, Version: version}}, t.TempDir(), srv.URL, zerolog.Nop())
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Load(context.Background(), db); err != nil {
			t.Fatal(err)
		}
	}
	count := func() (n int) {
		t.Helper()
		if err := db.Get(&n, `SELECT COUNT(*) FROM nza_zorgactiviteiten`); err != nil {
			t.Fatal(err)
		}
		return n
	}
	version := func() (v string) {
		t.Helper()
		if err := db.Get(&v, `SELECT version FROM nza_tables WHERE table_name = 'zorgactiviteiten'`); err != nil {
			t.Fatal(err)
		}
		return v
	}

	load("PUC_1", "20251001")
	db.MustExec(`INSERT INTO nza_zorgactiviteiten (Zorgactiviteit_code) VALUES ('marker')`)
	load("PUC_1", "20251001") // same version: staging is kept, the marker stays
	if count() != 3 || version() != "20251001" {
		t.Fatalf("an up-to-date table must not be reloaded (and stays in the overview): %d rows, %s", count(), version())
	}
	load("PUC_3", "20260101") // new version: reloaded, the marker is gone
	if count() != 2 || version() != "20260101" {
		t.Fatalf("a new version must be reloaded: %d rows, %s", count(), version())
	}
}

func TestNewValidates(t *testing.T) {
	for _, tables := range [][]Table{
		nil,
		{{Table: "x", PUC: "", Version: "1"}},
		{{Table: "Bad-Name", PUC: "P", Version: "1"}},
		{{Table: "x", PUC: "P", Version: "1"}, {Table: "x", PUC: "Q", Version: "1"}},
	} {
		if _, err := New("nza", tables, t.TempDir(), "", zerolog.Nop()); err == nil {
			t.Errorf("%+v should be refused", tables)
		}
	}
}

func TestToUTF8KeepsUTF8(t *testing.T) {
	if got := string(toUTF8([]byte("\xEF\xBB\xBFcode;één"))); got != "code;één" {
		t.Fatalf("UTF-8 with BOM: %q", got)
	}
}
