package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/SanteonNL/fenix/internal/config"
	"github.com/SanteonNL/fenix/internal/conformance"
	"github.com/SanteonNL/fenix/internal/converter"
	"github.com/SanteonNL/fenix/internal/querycompiler"
	"github.com/jmoiron/sqlx"
	"github.com/rs/zerolog"
)

// loadSourceConformance builds conformance resources (CodeSystems, ValueSets, ...)
// from source data and adds them to the store the FHIR API serves.
//
// For every source that loads data, each queries/<source>/conformance/*.sql
// runs once against the staging database, in the same row format as the
// queries/<source>/fhir conversions. Unlike those, a conformance query is not
// per patient and not run per request: its resources are code tables that
// every request shares (e.g. the NZa tables of the source type nza, see
// queries/nza/conformance/codesystem.sql). A complete CodeSystem replaces the
// fragment of the same url and version that a package brought.
//
// The source's tables must be in staging: load them first (-cmd load <source>,
// or serve-all), with a persistent staging database for a plain serve.
func loadSourceConformance(ctx context.Context, db *sqlx.DB, cfg *config.Config, repoRoot string,
	profileSvc *converter.ProfileService, conceptMapSvc *converter.ConceptMapService, store *conformance.Store, log *zerolog.Logger,
) {
	for _, q := range conformanceQueries(ctx, cfg, repoRoot, nil, log) {
		start := time.Now()
		n, err := convertConformance(ctx, db, q.path, profileSvc, conceptMapSvc, store, log)
		ev := log.Info()
		if err != nil {
			ev = log.Warn().Err(err)
		} else if n == 0 {
			ev = log.Warn().Str("hint", "load the source into a persistent staging database first: -cmd load "+q.source)
		}
		ev.Str("source", q.source).Str("sql", q.path).Int("resources", n).Dur("duration", time.Since(start)).
			Msg("Conformance resources built from source")
	}
}

// conformanceQuery is one queries/<source>/conformance/*.sql file.
type conformanceQuery struct{ source, path string }

// conformanceQueries lists the conformance SQL files of the sources that load data, sorted by
// source and file; only those of the named sources when names is not empty.
func conformanceQueries(ctx context.Context, cfg *config.Config, repoRoot string, names []string, log *zerolog.Logger) []conformanceQuery {
	return sourceQueryFiles(ctx, cfg, repoRoot, "conformance", names, log)
}

// sourceQueryFiles lists queries/<source>/<subdir>/*.sql of the sources that load data, sorted
// by source and file; only those of the named sources when names is not empty.
func sourceQueryFiles(ctx context.Context, cfg *config.Config, repoRoot, subdir string, names []string, log *zerolog.Logger) []conformanceQuery {
	want := map[string]bool{}
	for _, n := range names {
		if _, ok := cfg.Sources[n]; !ok {
			log.Warn().Str("source", n).Msg("Source not found in config, skipping")
		}
		want[n] = true
	}
	root := cfg.QueriesRoot(ctx, repoRoot, *log)
	sources := make([]string, 0, len(cfg.Sources))
	for name, sc := range cfg.Sources {
		if sc.LoadsData() && (len(want) == 0 || want[name]) {
			sources = append(sources, name)
		}
	}
	sort.Strings(sources)
	var out []conformanceQuery
	for _, name := range sources {
		dir := filepath.Join(root, "queries", name, subdir)
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue // most sources have none
		}
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".sql") {
				out = append(out, conformanceQuery{source: name, path: filepath.Join(dir, e.Name())})
			}
		}
	}
	return out
}

// buildConformance runs one conformance SQL file and returns its resources.
func buildConformance(ctx context.Context, db *sqlx.DB, path string,
	profileSvc *converter.ProfileService, conceptMapSvc *converter.ConceptMapService, log *zerolog.Logger,
) ([]interface{}, error) {
	query, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	rendered, err := querycompiler.RenderSQL(string(query), nil)
	if err != nil {
		return nil, err
	}
	// A converter of its own: no findings (these are not patient data) and no shared tuning.
	return converter.NewFHIRConverter(db, *log, profileSvc, conceptMapSvc).ConvertSQLContext(ctx, rendered)
}

// convertConformance runs one conformance SQL file and adds its resources to the store.
func convertConformance(ctx context.Context, db *sqlx.DB, path string,
	profileSvc *converter.ProfileService, conceptMapSvc *converter.ConceptMapService, store *conformance.Store, log *zerolog.Logger,
) (int, error) {
	resources, err := buildConformance(ctx, db, path, profileSvc, conceptMapSvc, log)
	if err != nil {
		return 0, err
	}
	added := 0
	for _, r := range resources {
		raw, err := json.Marshal(r)
		if err != nil {
			return added, err
		}
		ok, err := store.Add(raw, path)
		if err != nil {
			return added, err
		}
		if ok {
			added++
		}
	}
	return added, nil
}

// exportSourceConformance (-cmd conformance [source ...]) writes the resources that the
// conformance queries build, the same the API server serves, as files: one pretty-printed
// resource per file, conformance/<source>/<ResourceType>-<id>.json in the output directory
// (the timestamped run directory when output.local.useTimestamp is on). Each CodeSystem and
// ValueSet also goes out in the HipsETL csv formats (conformance.HipsCSV), under
// hipsetl/<source>/valuesets/ and hipsetl/<source>/codesystems/, ready to copy to HipsETL.
// Nothing else runs: no transforms, no patient conversions. It returns the number of
// resources written.
func exportSourceConformance(ctx context.Context, db *sqlx.DB, cfg *config.Config, repoRoot string, names []string,
	write func(name string, data []byte) (string, error), log *zerolog.Logger,
) int {
	queries := conformanceQueries(ctx, cfg, repoRoot, names, log)
	if len(queries) == 0 {
		log.Warn().Strs("sources", names).Msg("No conformance queries found (queries/<source>/conformance/*.sql of a source that loads data)")
		return 0
	}
	profileSvc, conceptMapSvc, _, _, _, _ := loadTerminology(cfg, repoRoot, log)
	written := 0
	for _, q := range queries {
		resources, err := buildConformance(ctx, db, q.path, profileSvc, conceptMapSvc, log)
		if err == nil && len(resources) == 0 {
			err = fmt.Errorf("no resources (load the source first: -cmd load %s)", q.source)
		}
		if err != nil {
			log.Error().Err(err).Str("source", q.source).Str("sql", q.path).Msg("Conformance export failed")
			continue
		}
		dir, hipsFiles := "", 0
		for _, r := range resources {
			data, err := json.MarshalIndent(r, "", "  ")
			if err != nil {
				log.Error().Err(err).Str("sql", q.path).Msg("Failed to marshal conformance resource")
				continue
			}
			var head struct{ ResourceType, ID string }
			_ = json.Unmarshal(data, &head)
			file, err := write(filepath.Join("conformance", q.source, head.ResourceType+"-"+head.ID+".json"), data)
			if err != nil {
				log.Error().Err(err).Msg("Failed to write conformance resource")
				continue
			}
			dir = filepath.Dir(file)
			written++
			hips, err := conformance.HipsCSV(data)
			if err != nil {
				log.Warn().Err(err).Str("sql", q.path).Str("id", head.ID).Msg("No HipsETL csv for conformance resource")
			}
			for _, h := range hips {
				if _, err := write(filepath.Join("hipsetl", q.source, h.Path), h.Data); err != nil {
					log.Error().Err(err).Msg("Failed to write HipsETL csv")
					continue
				}
				hipsFiles++
			}
		}
		log.Info().Str("source", q.source).Str("sql", q.path).Int("resources", len(resources)).Str("dir", dir).
			Int("hipsetl_csv", hipsFiles).Msg("Conformance resources exported")
	}
	return written + exportSourceTables(ctx, db, cfg, repoRoot, names, write, log)
}

// exportSourceTables (part of -cmd conformance [source ...]) writes the csv files that a source
// builds directly with SQL for HipsETL, next to the generic export of its CodeSystems:
//
//   - queries/<source>/valueset/<Name>.sql: one SELECT whose columns, in order, are those of
//     conformance.HipsValueSetHeader, written as hipsetl/<source>/valuesets/valueset_<Name>.csv.
//     For a code table whose HipsETL file differs from the generic export of its CodeSystem
//     (e.g. CIBG: another name, codes padded to 8 digits).
//   - queries/<source>/info/<Name>.sql: one SELECT with any columns, written with its column
//     names as header as hipsetl/<source>/info/<Name>.csv. For information that goes with a code
//     table but is no valueset (e.g. the add-on medicines per CIBG indication).
//
// It returns the number of files written.
func exportSourceTables(ctx context.Context, db *sqlx.DB, cfg *config.Config, repoRoot string, names []string,
	write func(name string, data []byte) (string, error), log *zerolog.Logger,
) int {
	kinds := []struct {
		subdir string
		file   func(name string, columns []string, rows [][]string) (conformance.HipsFile, error)
	}{
		{"valueset", func(name string, columns []string, rows [][]string) (conformance.HipsFile, error) {
			if strings.Join(columns, ";") != strings.Join(conformance.HipsValueSetHeader, ";") {
				return conformance.HipsFile{}, fmt.Errorf("columns %s, want %s", strings.Join(columns, ";"), strings.Join(conformance.HipsValueSetHeader, ";"))
			}
			return conformance.HipsValueSetFile(name, rows)
		}},
		{"info", conformance.HipsInfoFile},
	}
	written := 0
	for _, kind := range kinds {
		for _, q := range sourceQueryFiles(ctx, cfg, repoRoot, kind.subdir, names, log) {
			name := strings.TrimSuffix(filepath.Base(q.path), filepath.Ext(q.path))
			columns, rows, err := sqlFileRows(ctx, db, q.path)
			if err == nil && len(rows) == 0 {
				err = fmt.Errorf("no rows (load the source first: -cmd load %s)", q.source)
			}
			var file conformance.HipsFile
			if err == nil {
				file, err = kind.file(name, columns, rows)
			}
			var path string
			if err == nil {
				path, err = write(filepath.Join("hipsetl", q.source, file.Path), file.Data)
			}
			if err != nil {
				log.Error().Err(err).Str("source", q.source).Str("sql", q.path).Msg("HipsETL csv export failed")
				continue
			}
			written++
			log.Info().Str("source", q.source).Str("sql", q.path).Int("rows", file.Rows).Str("file", path).Msg("HipsETL csv exported")
		}
	}
	return written
}

// sqlFileRows runs the SELECT of a SQL file and returns its column names and rows as text (NULL as "").
func sqlFileRows(ctx context.Context, db *sqlx.DB, path string) ([]string, [][]string, error) {
	query, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	result, err := db.QueryxContext(ctx, string(query))
	if err != nil {
		return nil, nil, err
	}
	defer result.Close()
	columns, err := result.Columns()
	if err != nil {
		return nil, nil, err
	}
	var rows [][]string
	for result.Next() {
		values, err := result.SliceScan()
		if err != nil {
			return nil, nil, err
		}
		row := make([]string, len(values))
		for i, v := range values {
			switch v := v.(type) {
			case nil:
			case []byte:
				row[i] = string(v)
			default:
				row[i] = fmt.Sprint(v)
			}
		}
		rows = append(rows, row)
	}
	return columns, rows, result.Err()
}
