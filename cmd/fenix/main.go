package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"net/http"

	"github.com/SanteonNL/fenix/internal/config"
	"github.com/SanteonNL/fenix/internal/conformance"
	"github.com/SanteonNL/fenix/internal/converter"
	"github.com/SanteonNL/fenix/internal/datasets"
	"github.com/SanteonNL/fenix/internal/deident"
	"github.com/SanteonNL/fenix/internal/fhirserver"
	"github.com/SanteonNL/fenix/internal/findings"
	"github.com/SanteonNL/fenix/internal/output"
	"github.com/SanteonNL/fenix/internal/querycompiler"
	"github.com/SanteonNL/fenix/internal/source"
	_ "github.com/SanteonNL/fenix/internal/source/cibg"
	_ "github.com/SanteonNL/fenix/internal/source/local"
	_ "github.com/SanteonNL/fenix/internal/source/luscii"
	_ "github.com/SanteonNL/fenix/internal/source/nza"
	_ "github.com/SanteonNL/fenix/internal/source/sftp"
	_ "github.com/SanteonNL/fenix/internal/source/sqldb"
	"github.com/google/uuid"
	"github.com/jmoiron/sqlx"
	"github.com/rs/zerolog"
	_ "modernc.org/sqlite"
)

var version = "dev"

var (
	configPath     = flag.String("config", "config/config.yaml", "Path to configuration file")
	sqlFile        = flag.String("sql", "", "SQL file with conversion queries (overrides config)")
	csvFile        = flag.String("file", "", "Specific CSV file to load (optional, loads all if omitted)")
	command        = flag.String("cmd", "all", "Command: load, convert, all, serve, serve-all, conformance, validate, findings")
	help           = flag.Bool("help", false, "Show help message")
	servePort      = flag.String("port", "127.0.0.1:8080", "Address for the FHIR API server (used with -cmd serve)")
	queryConfigDir = flag.String("query-config", "config/queries", "Query compiler config directory (used with -cmd serve)")
	sourceName     = flag.String("source", "hix", "Query compiler source name (used with -cmd serve)")
	groupID        = flag.String("group", "", "Query compiler group ID override (used with -cmd serve)")
	dataSource     = flag.String("data-source", "", "Source name from config to connect to directly, bypassing the staging DB (used with -cmd serve)")
)

func main() {
	flag.Parse()

	if *help {
		printHelp()
		return
	}

	// Find repository root
	repoRoot, err := findRepoRoot()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to find repository root: %v\n", err)
		os.Exit(1)
	}

	// Resolve config path
	resolvedConfigPath := resolveConfigPath(*configPath)
	cfg, err := config.LoadConfig(resolvedConfigPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to load configuration from %s: %v\n", resolvedConfigPath, err)
		os.Exit(1)
	}

	// Initialize logger with conditional colored output based on config
	var log zerolog.Logger
	if cfg.Environment == "dev" {
		// Development mode: colored console output
		output := zerolog.ConsoleWriter{Out: os.Stderr}
		output.TimeFormat = "15:04:05"
		log = zerolog.New(output).With().Timestamp().Logger()
	} else {
		// Production mode: JSON output
		log = zerolog.New(os.Stderr).With().Timestamp().Logger()
	}

	// Set global log level (dev defaults to debug, prod to info)
	level, err := zerolog.ParseLevel(cfg.EffectiveLogLevel())
	if err != nil {
		level = zerolog.InfoLevel
	}
	zerolog.SetGlobalLevel(level)
	log.Info().Str("environment", cfg.Environment).Str("logLevel", level.String()).Msg("Logger initialized")

	log.Info().Str("config", resolvedConfigPath).Msg("Configuration loaded")

	// The findings dashboard reads the findings files and the concept maps; it needs neither the
	// staging database nor any output.
	if *command == "findings" {
		dir := resolvePath(repoRoot, cfg.Output.FindingsDir())
		profileSvc, conceptMapSvc, conceptMapsDir, obsDefs, _, _ := loadTerminology(cfg, repoRoot, &log)
		logFindingsLocation(&log, *servePort, dir)
		if err := http.ListenAndServe(*servePort, fhirserver.NewToolsServer(dir, conceptMapsDir, profileSvc, conceptMapSvc, obsDefs, log)); err != nil {
			log.Fatal().Err(err).Msg("Findings dashboard stopped")
		}
		return
	}

	// Static SQL validation needs neither the staging database nor any output.
	if *command == "validate" {
		if !runValidate(cfg, repoRoot, parseSourceNames(flag.Args()), &log) {
			os.Exit(1)
		}
		return
	}

	db, err := initializeStagingDatabase(cfg, repoRoot, &log)
	if err != nil {
		log.Fatal().Err(err).Msg("Failed to initialize database")
	}
	defer db.Close()

	// Initialize output manager
	outputDir := resolvePath(repoRoot, cfg.Output.Local.Dir)
	var outputMgr *output.Manager
	if cfg.Output.Local.UseTimestamp {
		outputMgr, err = output.NewManager(outputDir, cfg.Output.Local.ArchiveCount, &log)
		if err != nil {
			log.Fatal().Err(err).Msg("Failed to initialize output manager")
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	sourceNames := parseSourceNames(flag.Args())

	// One RunID per CLI invocation, not per SQL file: de-identification
	// hashes a reference (e.g. Observation.subject) by hashing its id
	// directly, independent of whether the Patient it points at is in the
	// same batch (see deident.Deidentify) — that only lines up with the
	// Patient's own hashed id, produced by a separate runFHIRConversion
	// call for a different SQL file, if both calls share the same RunID.
	runID := uuid.NewString()

	switch *command {
	case "load":
		loadSources(ctx, db, cfg, repoRoot, sourceNames, &log)
		runTransforms(db, cfg, repoRoot, &log)
	case "convert":
		runTransforms(db, cfg, repoRoot, &log)
		runSourceQueries(db, cfg, repoRoot, outputMgr, runID, &log)
		convertToFHIR(db, cfg, repoRoot, outputMgr, runID, &log)
	case "all":
		loadSources(ctx, db, cfg, repoRoot, sourceNames, &log)
		runTransforms(db, cfg, repoRoot, &log)
		runSourceQueries(db, cfg, repoRoot, outputMgr, runID, &log)
		convertToFHIR(db, cfg, repoRoot, outputMgr, runID, &log)
	case "serve-all":
		loadSources(ctx, db, cfg, repoRoot, sourceNames, &log)
		runTransforms(db, cfg, repoRoot, &log)
		fallthrough
	case "serve":
		startFHIRServer(db, cfg, repoRoot, &log)
	case "conformance":
		write := func(name string, data []byte) (string, error) {
			if outputMgr != nil {
				return outputMgr.WriteFile(name, data)
			}
			path := filepath.Join(resolvePath(repoRoot, cfg.Output.Local.Dir), name)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return "", err
			}
			return path, os.WriteFile(path, data, 0o644)
		}
		if exportSourceConformance(ctx, db, cfg, repoRoot, sourceNames, write, &log) == 0 {
			log.Error().Msg("No conformance resources exported")
			os.Exit(1)
		}
	default:
		log.Fatal().Str("command", *command).Msg("Unknown command")
	}

	log.Info().Msg("Process completed successfully")
}

func initializeStagingDatabase(cfg *config.Config, repoRoot string, log *zerolog.Logger) (*sqlx.DB, error) {
	// Resolve a relative SQLite path against the repo root before handing off.
	if (cfg.Staging.Database == "" || cfg.Staging.Database == "sqlite") && cfg.Staging.Path != "" {
		cfg.Staging.Path = resolvePath(repoRoot, cfg.Staging.Path)
	}
	db, err := config.NewStagingDB(cfg)
	if err != nil {
		return nil, err
	}
	log.Info().Str("database", cfg.Staging.Database).Msg("Connected to staging database")
	return db, nil
}

func convertToFHIR(db *sqlx.DB, cfg *config.Config, repoRoot string, outputMgr *output.Manager, runID string, log *zerolog.Logger) {
	sqlPath := *sqlFile
	if sqlPath == "" {
		sqlPath = cfg.Inputs.SQLFile
	}
	if sqlPath == "" {
		log.Debug().Msg("No inputs.sqlFile configured, skipping generic FHIR conversion")
		return
	}
	runFHIRConversion(db, cfg, resolvePath(repoRoot, sqlPath), repoRoot, outputMgr, runID, log)
}

// parseSourceNames turns positional CLI args into a flat list of source names, accepting either
// space-separated args ("zbj-test pja sim") or comma-separated ones ("zbj-test,pja,sim"), or a mix.
func parseSourceNames(args []string) []string {
	var names []string
	for _, arg := range args {
		for _, name := range strings.Split(arg, ",") {
			name = strings.TrimSpace(name)
			if name != "" {
				names = append(names, name)
			}
		}
	}
	return names
}

// loadSources loads the named sources into the staging database. If sourceNames is empty, every
// source configured in cfg.Sources is loaded.
func loadSources(ctx context.Context, db *sqlx.DB, cfg *config.Config, repoRoot string, sourceNames []string, log *zerolog.Logger) {
	watermarkPath := config.WatermarkPath(cfg, repoRoot)

	fw, err := config.NewFileWriter(cfg, repoRoot)
	if err != nil {
		log.Error().Err(err).Msg("staging files: failed to create file writer — file output disabled")
	}

	sources := cfg.Sources
	if len(sourceNames) > 0 {
		sources = make(config.SourcesConfig, len(sourceNames))
		for _, name := range sourceNames {
			sc, ok := cfg.Sources[name]
			if !ok {
				log.Warn().Str("source", name).Msg("Source not found in config, skipping")
				continue
			}
			sources[name] = sc
		}
	}

	total := 0
	for _, sc := range sources {
		if sc.LoadsData() {
			total++
		}
	}

	overallStart := time.Now()
	loaded, failed, current := 0, 0, 0
	for name, sc := range sources {
		if !sc.LoadsData() {
			continue
		}
		current++
		src, err := config.BuildSource(name, sc, repoRoot, watermarkPath, *log)
		if err != nil {
			log.Error().Err(err).Str("source", name).Msg("Failed to build source")
			failed++
			continue
		}
		if fw != nil {
			if fa, ok := src.(source.FileWritable); ok {
				fa.SetFileWriter(fw)
			}
		}
		log.Info().Str("source", name).Int("current", current).Int("total", total).Msg("Loading source into staging database")
		start := time.Now()
		if err := src.Load(ctx, db); err != nil {
			log.Error().Err(err).Str("source", name).Dur("duration", time.Since(start)).Msg("Failed to load source")
			failed++
			continue
		}
		loaded++
		log.Info().Str("source", name).Dur("duration", time.Since(start)).Msg("Source loaded")
	}
	log.Info().Int("loaded", loaded).Int("failed", failed).Int("total", total).Dur("duration", time.Since(overallStart)).Msg("Staging load finished")
}

// runTransforms executes the cleaned/DWH-layer SQL files against the staging DB. The discovery
// and execution logic lives in the config package so that other consumers of fenix staging
// (e.g. the HipsETL dataset generator) run the exact same DWH layer. See config.RunTransforms.
func runTransforms(db *sqlx.DB, cfg *config.Config, repoRoot string, log *zerolog.Logger) {
	config.RunTransforms(db, cfg, repoRoot, log)
}

// runSourceQueries runs FHIR conversion for every SQL file found in queries/<sourceName>/fhir/.
func runSourceQueries(db *sqlx.DB, cfg *config.Config, repoRoot string, outputMgr *output.Manager, runID string, log *zerolog.Logger) {
	root := cfg.QueriesRoot(context.Background(), repoRoot, *log)
	for name, sc := range cfg.Sources {
		if !sc.LoadsData() {
			continue
		}
		queriesDir := resolvePath(root, "queries/"+name+"/fhir")
		entries, err := os.ReadDir(queriesDir)
		if err != nil {
			log.Warn().Str("dir", queriesDir).Msg("No query directory found, skipping FHIR conversion")
			continue
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".sql") {
				continue
			}
			runFHIRConversion(db, cfg, filepath.Join(queriesDir, e.Name()), repoRoot, outputMgr, runID, log)
		}
	}
}

// deidentifyBatch de-identifies resources in place against the ruleset
// configured at cfg.Deident.RulesetFile. runID must be the same for every
// batch that should be able to reference each other correctly (e.g. every
// SQL file in one CLI invocation) — a reference is hashed by its own id,
// independent of whether the resource it points at is in this batch (see
// deident.Deidentify), and that only matches that resource's own hashed id
// when both hashes are computed under the same RunContext.
func deidentifyBatch(cfg *config.Config, resources []interface{}, runID string) error {
	rs, err := config.LoadDeidentRuleset(cfg.Deident.RulesetFile)
	if err != nil {
		return err
	}
	key, err := cfg.DeidentKey()
	if err != nil {
		return err
	}

	deidResources := make([]deident.Resource, len(resources))
	for i, r := range resources {
		rt, val, _ := converter.Unwrap(r)
		deidResources[i] = deident.Resource{Type: rt, Value: val}
	}

	ctx := deident.RunContext{Key: key, RunID: runID}
	_, err = deident.Deidentify(deidResources, rs, nil, ctx, nil)
	return err
}

// logFindingsLocation says where the findings dashboard is and which folder it reads, and warns when
// that folder holds no findings yet (the usual reason for an empty dashboard).
func logFindingsLocation(log *zerolog.Logger, addr, dir string) {
	files, _ := filepath.Glob(filepath.Join(dir, "findings-*.jsonl"))
	url := "http://" + addr + "/findings"
	if len(files) == 0 {
		log.Warn().Str("url", url).Str("dir", dir).Msg("Findings dashboard: no findings files there yet; they are written when a conversion (-cmd all|convert) or a Group $export finishes, with this config")
		return
	}
	log.Info().Str("url", url).Str("dir", dir).Int("files", len(files)).Msg("Findings dashboard")
}

// newFindingsCollector builds the collector for data findings, per the output.findings config.
// With de-identification on, the findings keep only rules, paths and counts.
func newFindingsCollector(cfg *config.Config) *findings.Collector {
	c := findings.NewCollector()
	c.IncludeResources = cfg.Output.Findings.IncludeResources
	c.CountsOnly = cfg.Deident.Enabled
	p := cfg.Output.Findings.Profile
	c.Profile, c.ProfileMaxDistinct, c.ProfileSkip = p.Enabled, p.MaxDistinct, p.Skip
	return c
}

// runFHIRConversion executes one SQL file against the database and writes FHIR output.
func runFHIRConversion(db *sqlx.DB, cfg *config.Config, sqlPath string, repoRoot string, outputMgr *output.Manager, runID string, log *zerolog.Logger) {
	log.Info().Str("sql", sqlPath).Msg("Starting FHIR conversion")

	query, err := os.ReadFile(sqlPath)
	if err != nil {
		log.Error().Err(err).Str("file", sqlPath).Msg("Failed to read SQL file")
		return
	}
	// Render with no vars: any {{if .xxx}} pushdown filter (see
	// queries/sim/fhir/observation.sql, hix's SQL) simply evaluates to
	// false/absent, i.e. no filter — correct for a full batch export, as
	// opposed to the live server's per-request querycompiler.Resolve, which
	// supplies real vars from the request's query params.
	renderedQuery, err := querycompiler.RenderSQL(string(query), nil)
	if err != nil {
		log.Error().Err(err).Str("file", sqlPath).Msg("Failed to render SQL template")
		return
	}

	profileSvc, conceptMapSvc, _, obsDefs, _, _ := loadTerminology(cfg, repoRoot, log)

	conv := converter.NewFHIRConverter(db, *log, profileSvc, conceptMapSvc)
	conv.SetObservationDefinitions(obsDefs)
	conv.SetFindings(newFindingsCollector(cfg))
	conv.SetWarningsDir(resolvePath(repoRoot, cfg.Output.FindingsDir()))
	resources, err := conv.ConvertSQL(renderedQuery)
	// Flush before the error check: a failed run still has findings worth keeping.
	// queries/<source>/fhir/x.sql names its source; any other path has none.
	source := ""
	if d := filepath.Dir(sqlPath); filepath.Base(d) == "fhir" {
		source = filepath.Base(filepath.Dir(d))
	}
	if _, ferr := conv.FlushFindings(resolvePath(repoRoot, cfg.Output.FindingsDir()), runID, source, filepath.Base(sqlPath)); ferr != nil {
		log.Warn().Err(ferr).Msg("Failed to write data findings")
	}
	if err != nil {
		log.Error().Err(err).Msg("Conversion failed")
		return
	}

	if cfg.Deident.Enabled {
		if err := deidentifyBatch(cfg, resources, runID); err != nil {
			log.Error().Err(err).Str("sql", sqlPath).Msg("De-identification failed — output not written")
			return
		}
	}

	baseName := strings.TrimSuffix(filepath.Base(sqlPath), ".sql")
	ext := cfg.Output.Format
	if ext == "pretty" {
		ext = "json"
	}

	var data []byte
	switch cfg.Output.Format {
	case "ndjson":
		data, err = converter.ExportToNDJSON(resources)
	case "pretty":
		data, err = converter.ExportToPretty(resources)
	default:
		data, err = converter.ExportToJSON(resources)
	}
	if err != nil {
		log.Error().Err(err).Msg("Failed to marshal output")
		return
	}

	// Write output file using manager if available, otherwise write directly
	var outputFile string
	if outputMgr != nil {
		// Use timestamped output manager
		outputFile, err = outputMgr.WriteFile(baseName+"."+ext, data)
		if err != nil {
			log.Error().Err(err).Msg("Failed to write output file")
			return
		}
	} else {
		// Write directly to output directory
		outputDir := resolvePath(repoRoot, cfg.Output.Local.Dir)
		if err := os.MkdirAll(outputDir, 0755); err != nil {
			log.Fatal().Err(err).Msg("Failed to create output directory")
		}
		outputFile = filepath.Join(outputDir, baseName+"."+ext)
		if err := os.WriteFile(outputFile, data, 0644); err != nil {
			log.Error().Err(err).Str("file", outputFile).Msg("Failed to write output file")
			return
		}
	}

	log.Info().Str("file", outputFile).Int("resources", len(resources)).Msg("FHIR resources exported")
}

// connectSourceDirectly opens a database connection directly to the named source in cfg.Sources,
// bypassing the SQLite staging DB. Only "sqlserver" sources are supported.
func connectSourceDirectly(name string, cfg *config.Config, log *zerolog.Logger) *sqlx.DB {
	sc, ok := cfg.Sources[name]
	if !ok {
		log.Fatal().Str("source", name).Msg("Source not found in config")
	}
	if sc.Type != "sqldb" {
		log.Fatal().Str("source", name).Str("type", sc.Type).Msg("Direct connection only supported for sqldb sources")
	}
	var db *sqlx.DB
	var err error
	for attempt := 1; attempt <= 10; attempt++ {
		db, err = sqlx.Connect("sqlserver", sc.ConnectionString)
		if err == nil {
			break
		}
		log.Warn().Err(err).Int("attempt", attempt).Str("source", name).Msg("SQL Server not ready, retrying in 5s...")
		time.Sleep(5 * time.Second)
	}
	if err != nil {
		log.Fatal().Err(err).Str("source", name).Msg("Failed to connect directly to SQL Server")
	}
	log.Info().Str("source", name).Msg("Connected directly to SQL Server")
	return db
}

// loadTerminology loads FHIR profiles and ConceptMaps from wherever the config
// points: the repositories referenced by inputs.profiles / inputs.conceptMaps. It also returns the resolved ConceptMaps
// directory, which the ConceptMap editor writes back to, and the conformance
// store (folders + inputs.packages + inputs.terminologyServers, see loadConformance)
// and the dataset definitions of the packages with use "datasets".
func loadTerminology(cfg *config.Config, repoRoot string, log *zerolog.Logger) (*converter.ProfileService, *converter.ConceptMapService, string, *converter.ObservationDefinitions, *conformance.Store, *datasets.Catalog) {
	ctx := context.Background()

	profileSvc := converter.NewProfileService(*log)
	profilesDir, err := config.ResolveDir(ctx, cfg, cfg.Inputs.Profiles, repoRoot, *log)
	if err == nil && profilesDir != "" {
		err = profileSvc.LoadDir(profilesDir)
	}
	if err != nil {
		log.Warn().Err(err).Msg("Failed to load profiles")
	}

	conceptMapSvc := converter.NewConceptMapService(*log)
	conceptMapsDir, err := config.ResolveDir(ctx, cfg, cfg.Inputs.ConceptMaps, repoRoot, *log)
	if err == nil && conceptMapsDir != "" {
		err = conceptMapSvc.LoadDir(conceptMapsDir)
	}
	if err != nil {
		log.Warn().Err(err).Msg("Failed to load concept maps")
	}
	var valueSetsDir, defsDir string
	if cfg.Inputs.ValueSets.Source != "" {
		valueSetsDir, err = config.ResolveDir(ctx, cfg, cfg.Inputs.ValueSets, repoRoot, *log)
		if err == nil && valueSetsDir != "" {
			err = conceptMapSvc.LoadValueSetsDir(valueSetsDir)
		}
		if err != nil {
			log.Warn().Err(err).Msg("Failed to load valuesets")
		}
	}
	var obsDefs *converter.ObservationDefinitions // nil: Observation values are not checked against definitions
	if cfg.Inputs.ObservationDefinitions.Source != "" {
		defsDir, err = config.ResolveDir(ctx, cfg, cfg.Inputs.ObservationDefinitions, repoRoot, *log)
		if err == nil && defsDir != "" {
			obsDefs = converter.NewObservationDefinitions(conceptMapSvc, *log)
			err = obsDefs.LoadDir(defsDir)
		}
		if err != nil {
			log.Warn().Err(err).Msg("Failed to load observation definitions")
		}
	}
	datasetCatalog := datasets.NewCatalog()
	store, obsDefs := loadConformance(ctx, cfg, repoRoot, log, []string{profilesDir, conceptMapsDir, valueSetsDir, defsDir},
		profileSvc, conceptMapSvc, obsDefs, datasetCatalog)
	return profileSvc, conceptMapSvc, conceptMapsDir, obsDefs, store, datasetCatalog
}

// startFHIRServer starts the FHIR API server. It blocks until the server exits.
func startFHIRServer(stagingDB *sqlx.DB, cfg *config.Config, repoRoot string, log *zerolog.Logger) {
	// The pool belongs to the database being queried: the source named by
	// -data-source, else the staging database.
	db := stagingDB
	poolCfg, inMemory := cfg.Staging.Pool, cfg.Staging.IsInMemorySQLite()
	if *dataSource != "" {
		db = connectSourceDirectly(*dataSource, cfg, log)
		defer db.Close()
		poolCfg, inMemory = cfg.Sources[*dataSource].Pool, false
	}
	pool := poolCfg.Apply(db, inMemory)
	log.Info().Int("maxOpenConns", pool.MaxOpenConns).Int("maxIdleConns", pool.MaxIdleConns).Dur("connMaxLifetime", pool.ConnMaxLifetime).Msg("Database connection pool configured")

	// An explicit -query-config flag wins; otherwise inputs.queryConfig, else config/queries.
	qcRef := cfg.Inputs.QueryConfig
	if qcRef.Source == "" {
		qcRef = config.DirRef{Source: config.BuiltinSource, Path: "config/queries"}
	}
	configDir, err := config.ResolveDir(context.Background(), cfg, qcRef, repoRoot, *log)
	if err != nil {
		log.Fatal().Err(err).Msg("Failed to resolve query config")
	}
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "query-config" {
			configDir = resolvePath(repoRoot, *queryConfigDir)
		}
	})
	compiler, err := querycompiler.New(configDir, repoRoot)
	if err != nil {
		log.Fatal().Err(err).Str("configDir", configDir).Msg("Failed to initialise query compiler")
	}
	compiler.SetSQLBaseDir(cfg.QueriesRoot(context.Background(), repoRoot, *log))

	profileSvc, conceptMapSvc, conceptMapsDir, obsDefs, conformanceStore, datasetCatalog := loadTerminology(cfg, repoRoot, log)
	// Code tables from sources (e.g. type nza) live in staging, also when -data-source is used.
	loadSourceConformance(context.Background(), stagingDB, cfg, repoRoot, profileSvc, conceptMapSvc, conformanceStore, log)

	conv := converter.NewFHIRConverter(db, *log, profileSvc, conceptMapSvc)
	conv.SetConcurrency(cfg.Performance.EffectiveStatementWorkers(pool), cfg.Performance.BuildWorkers)
	conv.SetObservationDefinitions(obsDefs)
	conv.SetFindings(newFindingsCollector(cfg))
	conv.SetWarningsDir(resolvePath(repoRoot, cfg.Output.FindingsDir()))
	outputDir := resolvePath(repoRoot, cfg.Output.Local.Dir)

	var deidentRuleset *deident.Ruleset
	var deidentKey []byte
	if cfg.Deident.Enabled {
		rs, err := config.LoadDeidentRuleset(cfg.Deident.RulesetFile)
		if err != nil {
			log.Fatal().Err(err).Msg("Failed to load de-identification ruleset")
		}
		deidentKey, err = cfg.DeidentKey()
		if err != nil {
			log.Fatal().Err(err).Msg("Failed to load de-identification key")
		}
		deidentRuleset = &rs
	}

	srv := fhirserver.New(compiler, conv, *sourceName, *groupID, outputDir, deidentRuleset, deidentKey, conceptMapsDir, conceptMapSvc, *log)
	srv.SetExportTuning(cfg.Performance.ExportBatch(), cfg.Performance.ExportParallelism())
	srv.SetConformance(conformanceStore)
	srv.SetDatasets(datasetCatalog)
	srv.SetFindingsDir(resolvePath(repoRoot, cfg.Output.FindingsDir()))
	logFindingsLocation(log, *servePort, resolvePath(repoRoot, cfg.Output.FindingsDir()))
	log.Info().Str("url", "http://"+*servePort+"/terminology").Any("resources", conformanceStore.Count()).
		Msg("Terminology browser: the loaded CodeSystems and ValueSets")
	every, err := cfg.Output.FindingsFlushEvery()
	if err != nil {
		log.Fatal().Err(err).Msg("Invalid configuration")
	}
	srv.FlushFindingsEvery(every)

	addr := *servePort
	log.Info().Str("addr", addr).Str("source", *sourceName).Msg("Starting FHIR API server")
	if err := http.ListenAndServe(addr, srv.Handler()); err != nil {
		log.Fatal().Err(err).Msg("FHIR API server stopped")
	}
}

func printHelp() {
	fmt.Println(`CSV to FHIR Converter

Usage: fenix [options] [source ...]

  [source ...]     Source identifiers from config.yaml's "sources" section
                    (e.g. zbj-test). Accepts multiple space- or comma-
                    separated names (e.g. "zbj-test,pja,sim"). Only used by
                    -cmd load|all|serve-all to restrict which sources are
                    loaded. Omit to load all configured sources.

Options:
  -config string   Path to configuration file (default "config/config.yaml")
  -sql    string   SQL file with multi-statement conversion queries
  -file   string   Specific CSV file to load (optional)
  -cmd    string   load | convert | all | serve | serve-all | conformance | validate | findings  (default "all")
  -help            Show this help message

Findings dashboard (reads output/findings, no database):
  -cmd findings [-port 127.0.0.1:8080]   then open http://127.0.0.1:8080/findings
  The API server (-cmd serve) serves the same page at /findings.

Conformance export (code tables built from sources, e.g. nza, cibg):
  -cmd conformance [source ...]   run queries/<source>/conformance/*.sql against staging and
                                  write each resource to <output>/conformance/<source>/
                                  <ResourceType>-<id>.json (the same resources -cmd serve serves),
                                  and each CodeSystem and ValueSet in the HipsETL csv formats:
                                  <output>/hipsetl/<source>/valuesets/valueset_<name>.csv and
                                  (CodeSystem) <output>/hipsetl/<source>/codesystems/<name>.csv;
                                  and each queries/<source>/valueset/<Name>.sql (a SELECT in the
                                  HipsETL valueset columns) as <output>/hipsetl/<source>/valuesets/
                                  valueset_<Name>.csv, e.g. CIBG_IndicatiesCodelijst; and each
                                  queries/<source>/info/<Name>.sql as <output>/hipsetl/<source>/
                                  info/<Name>.csv, e.g. the add-on medicines per CIBG indication.
                                  Load the source first: -cmd load <source>.

Validate (static, reads the SQL text only, never runs it):
  -cmd validate [source ...]   check conversion SQL against the FHIR model and profiles
  -min-severity string         info | warning | error (default "info")
  -validate-json string        also write the report as JSON to this file
  Exits with status 1 when an error-level finding exists.

Examples:
  fenix -cmd load                    # load all configured sources
  fenix -cmd load zbj-test           # load only the "zbj-test" source
  fenix -cmd load zbj-test,pja,sim   # load multiple sources

Environment:
  Configure environment mode in config file:
    environment: dev   # Colored console output (useful for development)
    environment: prod  # JSON output (useful for production logging)

SQL file format:
  Multiple SELECT statements separated by ";".
  Required columns per row:
    resource_id  – root resource identifier
    id           – this row's identifier
    parent_id    – parent row's id (empty string for root rows)
    fhir_path    – e.g. "Patient", "Patient.name", "Patient.name.coding"
    <fields>     – any other column is a leaf field at this level
                   Use dot-notation for scalar nesting: "subject.reference"
                   Multiple rows with same fhir_path + parent_id → FHIR array

Example (patient_1.sql):
  -- Root patient
  SELECT patient_id AS resource_id, patient_id AS id, '' AS parent_id,
         'Patient' AS fhir_path, gender, birth_date AS birthDate
  FROM patients;

  -- Names (multiple rows per patient → Patient.name array)
  SELECT patient_id AS resource_id, name_id AS id, patient_id AS parent_id,
         'Patient.name' AS fhir_path, name_use AS "use", family, given
  FROM patient_names;

Configuration (config.yaml):
  database:
    type: sqlite
    path: data/fenix.db
  csv:
    inputDir: data/csv
    delimiter: ","
    hasHeader: true
  inputs:
    sqlFile: queries/hix/flat/patient_1.sql
  output:
    dir: output
    format: ndjson`)
}

// findRepoRoot finds the fenix repository root by looking for go.mod
func findRepoRoot() (string, error) {
	// Try current working directory
	cwd, err := os.Getwd()
	if err == nil {
		current := cwd
		for {
			if _, err := os.Stat(filepath.Join(current, "go.mod")); err == nil {
				return current, nil
			}
			parent := filepath.Dir(current)
			if parent == current {
				break
			}
			current = parent
		}
	}

	// Try relative to executable location
	ex, err := os.Executable()
	if err == nil {
		// Start from executable directory
		current := filepath.Dir(ex)
		for range 5 { // Search up 5 levels
			if _, err := os.Stat(filepath.Join(current, "go.mod")); err == nil {
				return current, nil
			}
			current = filepath.Dir(current)
		}
	}

	return "", fmt.Errorf("could not find fenix repository root (go.mod)")
}

// resolveConfigPath resolves the config path relative to project root
func resolveConfigPath(configPath string) string {
	// If absolute path, use as-is
	if filepath.IsAbs(configPath) {
		return configPath
	}

	// Try to find repo root
	repoRoot, err := findRepoRoot()
	if err == nil {
		candidate := filepath.Join(repoRoot, configPath)
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}

	// Fallback: try current working directory
	if _, err := os.Stat(configPath); err == nil {
		return configPath
	}

	// Return original path and let error handling deal with it
	return configPath
}

// resolvePath resolves a relative path from repo root
func resolvePath(repoRoot, relativePath string) string {
	if filepath.IsAbs(relativePath) {
		return relativePath
	}
	return filepath.Join(repoRoot, relativePath)
}
