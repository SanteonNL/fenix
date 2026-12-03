package cibg

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/jmoiron/sqlx"
)

func (s *Source) historyTable() string { return strings.ToLower(s.name + "_history") }

// previousURL is the "voorgaande publicaties" page next to the configured page, or "".
func (s *Source) previousURL() string {
	if strings.HasSuffix(s.pageURL, "/actuele-publicaties") {
		return strings.TrimSuffix(s.pageURL, "actuele-publicaties") + "voorgaande-publicaties"
	}
	return ""
}

// releaseDoc links a monthly group page on "voorgaande publicaties", e.g.
// /documenten/2026/10/20/add-on-documenten-november-2026 (also "add-on-document-...").
// The month in its slug is not reliable (the page of 2026-01-20 says januari and holds
// februari); its date is the publication date of the release's Excel document.
var releaseDoc = regexp.MustCompile(`href="([^"]*/documenten/(\d{4})/(\d{2})/(\d{2})/add-on-document(?:en)?-[^"/?#]*)"`)

// updateHistory adds every release that is not in the history yet: current (when given),
// those on the "voorgaande publicaties" page and those in the cache. A release that fails
// is logged and skipped; the history is never required for a load to succeed.
func (s *Source) updateHistory(ctx context.Context, db *sqlx.DB, current *Release) {
	have, err := s.historyVersions(db)
	if err != nil {
		s.log.Warn().Err(err).Str("source", s.name).Msg("cibg: history not readable")
		return
	}
	add := func(rel Release) {
		if have[rel.Version] {
			if rel.Published != "" { // a release from the cache gets its date once its page is read
				_, _ = db.Exec(db.Rebind(`UPDATE "`+s.historyTable()+`" SET published = ? WHERE version = ? AND published = ''`),
					rel.Published, rel.Version)
			}
			return
		}
		rows, _, err := s.rows(ctx, rel)
		if err == nil {
			err = s.addToHistory(db, rel, rows)
		}
		if err != nil {
			s.log.Warn().Err(err).Str("source", s.name).Str("release", rel.Name).Msg("cibg: release not added to the history")
			return
		}
		have[rel.Version] = true
		s.log.Info().Str("source", s.name).Str("release", rel.Name).Msg("cibg: release added to the history")
	}

	if current != nil {
		add(*current)
	}
	for _, rel := range s.cachedReleases() {
		add(rel)
	}
	if u := s.previousURL(); u != "" {
		page, err := s.get(ctx, u)
		if err != nil {
			s.log.Warn().Err(err).Str("source", s.name).Msg("cibg: previous releases not checked")
			return
		}
		published := s.publishedDates(db)
		for _, m := range releaseDoc.FindAllSubmatch(page, -1) {
			if published[string(m[2])+"-"+string(m[3])+"-"+string(m[4])] {
				continue // a release of that date is in the history: the page is not even read
			}
			group := resolve(u, string(m[1]))
			doc, err := s.get(ctx, group)
			if err != nil {
				s.log.Warn().Err(err).Str("source", s.name).Str("url", group).Msg("cibg: previous release not read")
				continue
			}
			rel, err := parseRelease(doc, group)
			if err != nil {
				s.log.Warn().Err(err).Str("source", s.name).Str("url", group).Msg("cibg: previous release not found")
				continue
			}
			add(rel)
		}
	}
}

// publishedDates are the publication dates (yyyy-mm-dd) of the releases in the history.
func (s *Source) publishedDates(db *sqlx.DB) map[string]bool {
	var dates []string
	_ = db.Select(&dates, `SELECT DISTINCT published FROM "`+s.historyTable()+`" WHERE published != ''`)
	out := map[string]bool{}
	for _, d := range dates {
		out[d] = true
	}
	return out
}

// cachedReleases are the releases whose zip is in the cache dir: the Excel releases
// (addon-gs-<maand>-<jaar>.zip) and the older csv datasets (dataset-gs-<maand>-<jaar>.zip,
// e.g. the "Dataset Add-on_GS" zips of 2017-2025 the CIBG supplies on request), sorted by
// version. A month with both is listed once, as its Excel release.
func (s *Source) cachedReleases() []Release {
	byVersion := map[string]Release{}
	for _, dataset := range []bool{true, false} { // the Excel release, read last, wins
		pattern := "addon-gs-*.zip"
		if dataset {
			pattern = "dataset-gs-*.zip"
		}
		files, _ := filepath.Glob(filepath.Join(s.cacheDir, pattern))
		for _, f := range files {
			slug := strings.TrimSuffix(filepath.Base(f), ".zip")
			if my := monthYear.FindStringSubmatch(slug); my != nil {
				rel := Release{Slug: slug, Name: my[1] + "-" + my[2], Version: my[2] + "-" + months[my[1]], Dataset: dataset}
				byVersion[rel.Version] = rel
			}
		}
	}
	out := make([]Release, 0, len(byVersion))
	for _, rel := range byVersion {
		out = append(out, rel)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Version < out[j].Version })
	return out
}

// historyVersions returns the versions in the history, creating the table when it is missing.
func (s *Source) historyVersions(db *sqlx.DB) (map[string]bool, error) {
	table := `"` + s.historyTable() + `"`
	var versions []string
	if err := db.Select(&versions, "SELECT DISTINCT version FROM "+table); err != nil {
		text := "TEXT"
		if db.DriverName() == "sqlserver" {
			text = "NVARCHAR(4000)"
		}
		if _, err := db.Exec(fmt.Sprintf("CREATE TABLE %s (version %s, release %s, published %s, code %s, display %s, definition %s)",
			table, text, text, text, text, text, text)); err != nil {
			return nil, err
		}
	}
	have := map[string]bool{}
	for _, v := range versions {
		have[v] = true
	}
	return have, nil
}

// addToHistory replaces the release's indications in the history: one row per IndicatieNr.
func (s *Source) addToHistory(db *sqlx.DB, rel Release, rows [][]string) error {
	if _, err := s.historyVersions(db); err != nil { // creates the table if needed
		return err
	}
	col := map[string]int{}
	for i, h := range rows[0] {
		col[strings.ToLower(strings.TrimSpace(h))] = i
	}
	ci, ok1 := col["indicatienr"]
	di, ok2 := col["verkorteindicatie"]
	fi, ok3 := col["indicatie"]
	if !ok1 || !ok2 || !ok3 {
		return fmt.Errorf("columns IndicatieNr, VerkorteIndicatie and Indicatie expected, header is %q", rows[0])
	}
	cell := func(r []string, i int) string {
		if i < len(r) {
			return strings.TrimSpace(r[i])
		}
		return ""
	}
	type ind struct{ display, definition string }
	seen := map[string]ind{}
	var codes []string
	for _, r := range rows[1:] {
		code := cell(r, ci)
		if code == "" {
			continue
		}
		if _, ok := seen[code]; !ok {
			codes = append(codes, code)
			seen[code] = ind{cell(r, di), cell(r, fi)}
		}
	}
	if len(codes) == 0 {
		return fmt.Errorf("no indications in release %s", rel.Name)
	}

	tx, err := db.Beginx()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	table := `"` + s.historyTable() + `"`
	if _, err := tx.Exec(tx.Rebind("DELETE FROM "+table+" WHERE version = ?"), rel.Version); err != nil {
		return err
	}
	stmt, err := tx.Preparex(tx.Rebind("INSERT INTO " + table + " (version, release, published, code, display, definition) VALUES (?, ?, ?, ?, ?, ?)"))
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, c := range codes {
		if _, err := stmt.Exec(rel.Version, rel.Name, rel.Published, c, seen[c].display, seen[c].definition); err != nil {
			return err
		}
	}
	return tx.Commit()
}
