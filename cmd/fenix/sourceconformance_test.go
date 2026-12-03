package main

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/SanteonNL/fenix/internal/config"
	"github.com/SanteonNL/fenix/internal/conformance"
	"github.com/SanteonNL/fenix/internal/converter"
	"github.com/jmoiron/sqlx"
	"github.com/rs/zerolog"
	_ "modernc.org/sqlite"
)

// queries/nza/conformance/codesystem.sql on a few rows as the nza source loads them: one
// CodeSystem per specialism for diagnoses, zorgtype merged over specialisms, and per code the
// latest description, older ones as designation and the validity period as properties.
func TestNzaCodeSystemSQL(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	sqlPath := filepath.Join(filepath.Dir(file), "..", "..", "queries", "nza", "conformance", "codesystem.sql")

	db := sqlx.MustOpen("sqlite", filepath.Join(t.TempDir(), "staging.db"))
	defer db.Close()
	for _, q := range []string{
		`CREATE TABLE nza_typeringslijst (Specialisme_code_AGB TEXT, As_code TEXT, Component_Code TEXT,
			Component_omschrijving_kort TEXT, Component_omschrijving_lang TEXT, Ingangsdatum TEXT, Afloopdatum TEXT)`,
		// zorgtype 11 in two specialisms (merged), with an older description
		`INSERT INTO nza_typeringslijst VALUES ('0301','1','11','reguliere zorg','reguliere zorg','20020401','20111231')`,
		`INSERT INTO nza_typeringslijst VALUES ('0301','1','11','Reguliere zorg','Reguliere zorg','20120101','')`,
		`INSERT INTO nza_typeringslijst VALUES ('0313','1','11','Reguliere zorg','Reguliere zorg','20120101','')`,
		// diagnoses: 0313 (open) and 0303 (retired)
		`INSERT INTO nza_typeringslijst VALUES ('0313','3','601','Astma','Astma, COPD, emfyseem','20020401','')`,
		`INSERT INTO nza_typeringslijst VALUES ('0303','3','250','hals','','20020401','20131231')`,
		`CREATE TABLE nza_zorgactiviteiten (Zorgactiviteit_code TEXT, Zorgactiviteit_omschrijving TEXT, Ingangsdatum TEXT, Einddatum TEXT)`,
		`INSERT INTO nza_zorgactiviteiten VALUES ('038853','Coloscopie','20020401','')`,
		`CREATE TABLE nza_tables (table_name TEXT, puc TEXT, version TEXT, file TEXT)`,
		`INSERT INTO nza_tables VALUES ('typeringslijst','PUC_A','20250501','t.csv'), ('zorgactiviteiten','PUC_B','20251001','z.csv')`,
	} {
		db.MustExec(q)
	}

	log := zerolog.Nop()
	store := conformance.NewStore(log)
	n, err := convertConformance(context.Background(), db, sqlPath, converter.NewProfileService(log),
		converter.NewConceptMapService(log), store, &log)
	if err != nil || n != 4 {
		t.Fatalf("want 4 CodeSystems (zorgtype, zorgactiviteit, diagnoses 0303 and 0313), got %d, %v", n, err)
	}

	c, found, err := store.LookupCode("https://declaratie.nza.nl/zorgtype|20250501", "11")
	if err != nil || !found || c.Display != "Reguliere zorg" || c.Retired() || c.Property("effectiveDate") != "2002-04-01" ||
		c.Property("retirementDate") != "" || len(c.Designations) != 1 || c.Designations[0].Value != "reguliere zorg" {
		t.Fatalf("zorgtype 11: %+v %v", c, err)
	}
	c, found, _ = store.LookupCode("urn:oid:2.16.840.1.113883.2.4.3.27.15.4.313", "601")
	if !found || c.Display != "Astma, COPD, emfyseem" {
		t.Fatalf("diagnosis 0313/601 (long description wins): %+v", c)
	}
	c, found, _ = store.LookupCode("urn:oid:2.16.840.1.113883.2.4.3.27.15.4.303", "250")
	if !found || c.Display != "hals" || !c.Retired() || c.Property("retirementDate") != "2013-12-31" {
		t.Fatalf("diagnosis 0303/250 (short description when no long one, retired): %+v", c)
	}
	if _, found, _ = store.LookupCode("urn:oid:2.16.840.1.113883.2.4.3.27.15.4.313", "250"); found {
		t.Fatal("a code of another specialism must not be in 0313")
	}
	c, found, _ = store.LookupCode("CodeSystem/nza-zorgactiviteit", "038853")
	if !found || c.Version != "20251001" || c.Name != "NzaZorgactiviteit" || c.Content != "complete" {
		t.Fatalf("zorgactiviteit: %+v", c)
	}
}

// queries/cibg/conformance/codesystem.sql: one CodeSystem with every indication of the
// history; per code the texts of its latest release, older short texts as designation and
// its validity (first and last release) as properties.
func TestCibgCodeSystemSQL(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	sqlPath := filepath.Join(filepath.Dir(file), "..", "..", "queries", "cibg", "conformance", "codesystem.sql")

	db := sqlx.MustOpen("sqlite", filepath.Join(t.TempDir(), "staging.db"))
	defer db.Close()
	for _, q := range []string{
		`CREATE TABLE cibg_history (version TEXT, release TEXT, published TEXT, code TEXT, display TEXT, definition TEXT)`,
		// 54: in all three releases, short text changed in december
		`INSERT INTO cibg_history VALUES ('2026-10','oktober-2026','','54','RCC (Volw.)','In combinatie met interferon alfa-2a, niercelkanker.')`,
		`INSERT INTO cibg_history VALUES ('2026-11','november-2026','','54','RCC (Volw.)','In combinatie met interferon alfa-2a, niercelkanker.')`,
		`INSERT INTO cibg_history VALUES ('2026-12','december-2026','2026-11-18','54','RCC, Adv of m (Volw.)','In combinatie met interferon alfa-2a, niercelkanker.')`,
		// 77: dropped after november
		`INSERT INTO cibg_history VALUES ('2026-10','oktober-2026','','77','Oud','Oude indicatie.')`,
		`INSERT INTO cibg_history VALUES ('2026-11','november-2026','','77','Oud','Oude indicatie.')`,
		// 99999999: new in december
		`INSERT INTO cibg_history VALUES ('2026-12','december-2026','2026-11-18','99999999','Overig','Overig (Niet nader gespecificeerd).')`,
		`CREATE TABLE cibg_release (release TEXT, version TEXT, published TEXT, url TEXT, file TEXT)`,
		`INSERT INTO cibg_release VALUES ('december-2026','2026-12','2026-11-18','https://www.farmatec.nl/documenten/x','Addon_GS-december-2026.xlsx')`,
	} {
		db.MustExec(q)
	}

	log := zerolog.Nop()
	store := conformance.NewStore(log)
	n, err := convertConformance(context.Background(), db, sqlPath, converter.NewProfileService(log),
		converter.NewConceptMapService(log), store, &log)
	if err != nil || n != 1 {
		t.Fatalf("want 1 CodeSystem, got %d, %v", n, err)
	}
	c, found, err := store.LookupCode("http://farmatec.nl|2026-12", "54")
	if err != nil || !found || c.Display != "RCC, Adv of m (Volw.)" ||
		c.Definition != "In combinatie met interferon alfa-2a, niercelkanker." || c.Content != "complete" || c.Name != "CibgAddonIndicatie" ||
		c.Retired() || c.Property("effectiveDate") != "2026-10-01" || c.Property("retirementDate") != "" ||
		len(c.Designations) != 1 || c.Designations[0].Value != "RCC (Volw.)" {
		t.Fatalf("indication 54 (current, text changed): %+v %v", c, err)
	}
	c, found, _ = store.LookupCode("CodeSystem/cibg-addon-indicatie", "77")
	if !found || !c.Retired() || c.Property("retirementDate") != "2026-11-30" || c.Display != "Oud" {
		t.Fatalf("indication 77 (dropped after november): %+v", c)
	}
	c, found, _ = store.LookupCode("CodeSystem/cibg-addon-indicatie", "99999999")
	if !found || c.Retired() || c.Property("effectiveDate") != "2026-12-01" {
		t.Fatalf("indication 99999999 (new in december): %+v", c)
	}
	e, ok := store.Read("CodeSystem", "cibg-addon-indicatie")
	if !ok {
		t.Fatal("CodeSystem/cibg-addon-indicatie not found")
	}
	raw, _ := e.Content()
	if !strings.Contains(string(raw), `"count":3`) || !strings.Contains(string(raw), "Historie: 3 releases, vanaf 2026-10") {
		t.Fatalf("count must be 3 indications over 3 releases: %.600s", raw)
	}
}

// -cmd conformance: only the named sources, one file per resource under conformance/<source>/,
// and nothing for a source whose tables are not in staging.
func TestExportSourceConformance(t *testing.T) {
	root := t.TempDir()
	for src, sql := range map[string]string{
		"cibg":  "SELECT 'cs-a' AS resource_id, 'cs-a' AS id, '' AS parent_id, 'CodeSystem' AS fhir_path, 'http://a' AS url, 'active' AS status, 'complete' AS content FROM cibg_release",
		"other": "SELECT 'cs-b' AS resource_id, 'cs-b' AS id, '' AS parent_id, 'CodeSystem' AS fhir_path, 'http://b' AS url, 'active' AS status, 'complete' AS content",
	} {
		dir := filepath.Join(root, "queries", src, "conformance")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "codesystem.sql"), []byte(sql), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg := &config.Config{Sources: config.SourcesConfig{"cibg": {Type: "cibg"}, "other": {Type: "cibg"}}}
	db := sqlx.MustOpen("sqlite", filepath.Join(t.TempDir(), "staging.db"))
	defer db.Close()
	log := zerolog.Nop()
	files := map[string]string{}
	write := func(name string, data []byte) (string, error) {
		files[filepath.ToSlash(name)] = string(data)
		return name, nil
	}

	// cibg is not loaded yet: no file.
	if n := exportSourceConformance(context.Background(), db, cfg, root, []string{"cibg"}, write, &log); n != 0 || len(files) != 0 {
		t.Fatalf("an unloaded source must export nothing: %d %v", n, files)
	}
	db.MustExec(`CREATE TABLE cibg_release (version TEXT)`)
	db.MustExec(`INSERT INTO cibg_release VALUES ('2026-12')`)
	if n := exportSourceConformance(context.Background(), db, cfg, root, []string{"cibg"}, write, &log); n != 1 {
		t.Fatalf("want 1 file, got %d: %v", n, files)
	}
	got, ok := files["conformance/cibg/CodeSystem-cs-a.json"]
	if !ok || !strings.Contains(got, "\n  \"url\": \"http://a\"") {
		t.Fatalf("pretty-printed CodeSystem-cs-a.json expected, got %v", files)
	}
	for _, f := range []string{"hipsetl/cibg/valuesets/valueset_cs-a.csv", "hipsetl/cibg/codesystems/cs-a.csv"} {
		if _, ok := files[f]; !ok {
			t.Fatalf("HipsETL csv %s expected, got %v", f, files)
		}
	}
	if _, ok := files["conformance/other/CodeSystem-cs-b.json"]; ok {
		t.Fatal("only the named source is exported")
	}
}

// queries/cibg/valueset/CIBG_IndicatiesCodelijst.sql, written by -cmd conformance as the HipsETL
// valueset: name CIBG_IndicatiesCodelijst, codes padded to 8 digits, a withdrawn ("vervallen")
// text not used, and the Santeon dummy codes 9999999x added.
func TestCibgHipsEtlValueSet(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	repoRoot := filepath.Join(filepath.Dir(file), "..", "..")

	db := sqlx.MustOpen("sqlite", filepath.Join(t.TempDir(), "staging.db"))
	defer db.Close()
	for _, q := range []string{
		`CREATE TABLE cibg_history (version TEXT, release TEXT, published TEXT, code TEXT, display TEXT, definition TEXT)`,
		// 54: short text changed in december
		`INSERT INTO cibg_history VALUES ('2026-11','november-2026','','54','RCC (Volw.)','Niercelkanker.')`,
		`INSERT INTO cibg_history VALUES ('2026-12','december-2026','','54','RCC, Adv of m (Volw.)','Niercelkanker.')`,
		// 415: withdrawn in december, keeps its last real text
		`INSERT INTO cibg_history VALUES ('2026-11','november-2026','','415','Mammaca adjuvant','Adjuvant borstcarcinoom.')`,
		`INSERT INTO cibg_history VALUES ('2026-12','december-2026','','415','Vervallen indicatienummer 415.','Vervallen indicatienummer 415.')`,
		// 500: only ever withdrawn, left out
		`INSERT INTO cibg_history VALUES ('2026-12','december-2026','','500','Vervallen','Vervallen indicatienummer 500.')`,
		// 2017 dataset without short text: display is the full text
		`INSERT INTO cibg_history VALUES ('2017-01','januari-2017','','7','','Psoriasis.')`,
		`CREATE TABLE cibg_addon (ZindexNr TEXT, ArtikelNaam TEXT, ATC_Code TEXT, WerkzameStof TEXT, IndicatieNr TEXT, IndicatieSoort TEXT)`,
		`INSERT INTO cibg_addon VALUES ('1','KESIMPTA','L04AG12','Ofatumumab','54','Geregistreerd'), ('2','OCREVUS','L04AG08','Ocrelizumab','54','Off-label'), ('3','KESIMPTA 2','L04AG12','Ofatumumab','54','Geregistreerd')`,
		`CREATE TABLE cibg_release (release TEXT, version TEXT, published TEXT, url TEXT, file TEXT)`,
		`INSERT INTO cibg_release VALUES ('december-2026','2026-12','2026-11-18','','')`,
	} {
		db.MustExec(q)
	}
	cfg := &config.Config{Sources: config.SourcesConfig{"cibg": {Type: "cibg"}}}
	log := zerolog.Nop()
	files := map[string]string{}
	write := func(name string, data []byte) (string, error) {
		files[filepath.ToSlash(name)] = string(data)
		return name, nil
	}
	if n := exportSourceTables(context.Background(), db, cfg, repoRoot, []string{"cibg"}, write, &log); n != 2 {
		t.Fatalf("want valueset and info file, got %d: %v", n, files)
	}
	got := files["hipsetl/cibg/valuesets/valueset_CIBG_IndicatiesCodelijst.csv"]
	want := "valueset_name;system;code;display;definition;ordinalValue;version;conceptOrder\r\n" +
		"CIBG_IndicatiesCodelijst;http://farmatec.nl;00000007;Psoriasis.;Psoriasis.;;2026-12;1\r\n" +
		"CIBG_IndicatiesCodelijst;http://farmatec.nl;00000054;RCC, Adv of m (Volw.);Niercelkanker.;;2026-12;2\r\n" +
		"CIBG_IndicatiesCodelijst;http://farmatec.nl;00000415;Mammaca adjuvant;Adjuvant borstcarcinoom.;;2026-12;3\r\n"
	if !strings.HasPrefix(got, want) {
		t.Fatalf("valueset csv:\n%s\nwant it to start with:\n%s", got, want)
	}
	for _, code := range []string{"99999995", "99999996", "99999997", "99999998"} {
		if !strings.Contains(got, ";"+code+";") {
			t.Errorf("dummy code %s missing", code)
		}
	}
	if strings.Contains(got, "00000500") || strings.Contains(strings.ToLower(got), "vervallen") {
		t.Errorf("withdrawn texts must not be in the valueset:\n%s", got)
	}
}

// queries/cibg/info/CIBG_IndicatieGeneesmiddelen.sql: per indication code the distinct active
// substances, ATC codes and indication kinds of the add-on products, sorted.
func TestCibgIndicatieGeneesmiddelen(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	repoRoot := filepath.Join(filepath.Dir(file), "..", "..")
	db := sqlx.MustOpen("sqlite", filepath.Join(t.TempDir(), "staging.db"))
	defer db.Close()
	db.MustExec(`CREATE TABLE cibg_history (version TEXT, release TEXT, published TEXT, code TEXT, display TEXT, definition TEXT)`)
	db.MustExec(`INSERT INTO cibg_history VALUES ('2026-12','december-2026','','54','MS','MS.')`)
	db.MustExec(`CREATE TABLE cibg_release (release TEXT, version TEXT, published TEXT, url TEXT, file TEXT)`)
	db.MustExec(`INSERT INTO cibg_release VALUES ('december-2026','2026-12','','','')`)
	db.MustExec(`CREATE TABLE cibg_addon (ZindexNr TEXT, ArtikelNaam TEXT, ATC_Code TEXT, WerkzameStof TEXT, IndicatieNr TEXT, IndicatieSoort TEXT)`)
	db.MustExec(`INSERT INTO cibg_addon VALUES ('1','KESIMPTA','L04AG12','Ofatumumab','54','Geregistreerd'),
		('2','OCREVUS','L04AG08','Ocrelizumab','54','Off-label'), ('3','KESIMPTA 2','L04AG12','ofatumumab ','54','Geregistreerd')`)
	cfg := &config.Config{Sources: config.SourcesConfig{"cibg": {Type: "cibg"}}}
	log := zerolog.Nop()
	files := map[string]string{}
	write := func(name string, data []byte) (string, error) {
		files[filepath.ToSlash(name)] = string(data)
		return name, nil
	}
	exportSourceTables(context.Background(), db, cfg, repoRoot, []string{"cibg"}, write, &log)
	want := "code;werkzameStoffen;atcCodes;indicatieSoorten;version\r\n" +
		"00000054;OCRELIZUMAB | OFATUMUMAB;L04AG08 | L04AG12;Geregistreerd | Off-label;2026-12\r\n"
	if got := files["hipsetl/cibg/info/CIBG_IndicatieGeneesmiddelen.csv"]; got != want {
		t.Fatalf("info csv:\n%q\nwant\n%q", got, want)
	}
}
