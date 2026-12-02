package config

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/joho/godotenv"
	"gopkg.in/yaml.v3"
)

type Config struct {
	Environment string `yaml:"environment"` // "dev" (colored output) or "prod" (JSON output)
	LogLevel    string `yaml:"logLevel"`    // trace, debug, info, warn, error — defaults to debug in dev, info in prod

	// Field order mirrors the YAML order: each block is defined before it is referenced.
	Sources SourcesConfig `yaml:"sources"` // connections: where data and files come from
	Inputs  InputsConfig  `yaml:"inputs"`  // which files FENIX uses, as references into sources
	Staging StagingConfig `yaml:"staging"`
	Output  OutputConfig  `yaml:"output"`
	Deident DeidentConfig `yaml:"deident"`

	Performance PerformanceConfig `yaml:"performance"` // optional: connection pool and concurrency of the FHIR API server
}

// BuiltinSource is the name every config can reference without declaring it:
// the FENIX checkout itself (the repo root). Declare a source with the same
// name to override it.
const BuiltinSource = "repo"

// InputsConfig says which non-data files FENIX uses. Every entry is a DirRef into
// a source, so queries and terminology can live in their own (private) git
// repository instead of next to the binary. An unset entry means the default
// shown per field, i.e. a path inside the built-in "repo" source.
type InputsConfig struct {
	Queries                DirRef `yaml:"queries"`                // root that holds queries/<source>/fhir|dwh/*.sql and queries/dwh/cross; default: the repo root
	QueryConfig            DirRef `yaml:"queryConfig"`            // query compiler config (substitutions.yaml, sources/*); default: config/queries
	Profiles               DirRef `yaml:"profiles"`               // FHIR StructureDefinition .json files
	ConceptMaps            DirRef `yaml:"conceptMaps"`            // FHIR ConceptMap .json files
	ObservationDefinitions DirRef `yaml:"observationDefinitions"` // optional: FHIR ObservationDefinition .json files; an Observation value is checked against the definition of its code
	ValueSets              DirRef `yaml:"valueSets"`              // optional: FHIR ValueSet .json files; a code that is a member of the valueset a concept map targets needs no mapping
	SQLFile                string `yaml:"sqlFile"`                // optional single multi-statement SQL file, relative to the repo root (same as the -sql flag)

	// FHIR packages (package.tgz) whose conformance resources FENIX serves and uses, see PackageRef.
	Packages     []PackageRef `yaml:"packages"`
	PackageCache string       `yaml:"packageCache"` // where downloaded/extracted packages are kept; default .cache/packages (relative to the repo root)

	// Terminology servers for the ValueSets FENIX cannot expand itself (e.g. SNOMED ECL on the NTS), see TerminologyServer.
	TerminologyServers []TerminologyServer `yaml:"terminologyServers"`
}

// DirRef points at a directory inside a source. Only sources that hold files
// (type local or git) can be referenced.
type DirRef struct {
	Source string `yaml:"source"` // key in sources:, or "repo" for the FENIX checkout
	Path   string `yaml:"path"`   // sub-path inside the source
}

// DeidentConfig configures de-identification of FHIR output (internal/deident).
// Disabled by default: until RulesetFile points at a real resolved
// DeidentificationRuleset JSON file, both the CLI batch path and the live
// server run exactly as they do today.
type DeidentConfig struct {
	Enabled     bool   `yaml:"enabled"`
	RulesetFile string `yaml:"rulesetFile"` // path to a resolved (deident.Resolve output) DeidentificationRuleset JSON file
	KeyEnv      string `yaml:"keyEnv"`      // env var holding the base64-encoded HMAC key; defaults to FENIX_DEIDENT_KEY
}

// EffectiveKeyEnv returns the env var name to read the HMAC key from,
// defaulting to FENIX_DEIDENT_KEY.
func (dc DeidentConfig) EffectiveKeyEnv() string {
	if dc.KeyEnv != "" {
		return dc.KeyEnv
	}
	return "FENIX_DEIDENT_KEY"
}

// SourcesConfig maps source name (e.g. "luscii") to its configuration.
type SourcesConfig map[string]SourceConfig

// EndpointConfig configures one API endpoint for sources that support a list of endpoints (e.g. luscii).
type EndpointConfig struct {
	Path       string `yaml:"path"`        // URL path, e.g. /v1/export/patients
	Table      string `yaml:"table"`       // target staging table name
	SinceParam string `yaml:"since_param"` // query param for start date (enables incremental loading)
	EndParam   string `yaml:"end_param"`   // query param for end date (appended alongside since_param)
	IDField    string `yaml:"id_field"`    // response field used as PK for upsert deduplication
}

// TableConfig is one pinned NZa table of a source of type nza (see internal/source/nza).
type TableConfig struct {
	Table   string `yaml:"table"`   // staging table suffix: <source>_<table>
	PUC     string `yaml:"puc"`     // document identifier on puc.overheid.nl, e.g. PUC_789350_22
	Version string `yaml:"version"` // file version, as in "... v20250501.zip"
}

// SourceConfig configures one external data source.
// type: "luscii" calls the Luscii REST API; "local" reads files from a local directory;
// "git" is a clone of a (possibly private) git repository, files only;
// "sqldb" queries an external SQL database and loads results into staging;
// "sftp" downloads CSV/JSON files from a remote SFTP server;
// "nza" downloads pinned NZa code tables (dbc-pakket) from puc.overheid.nl;
// "cibg" downloads the latest add-on geneesmiddelen list (CIBG/Farmatec) when it is new.
type SourceConfig struct {
	Type             string                 `yaml:"type"`              // "luscii" | "local" | "sqldb" | "sftp" | "nza" | "cibg"
	BaseURL          string                 `yaml:"base_url"`          // luscii: REST base URL; nza: download handler (default puc.overheid.nl)
	APIKey           string                 `yaml:"api_key"`           // luscii: Bearer token
	Dir              string                 `yaml:"dir"`               // local: directory containing data files (.json or .csv)
	Delimiter        string                 `yaml:"delimiter"`         // local/csv/sftp: field delimiter, default ","
	ConnectionString string                 `yaml:"connection_string"` // sqldb: connection string for the external SQL database
	StagingDir       string                 `yaml:"staging_dir"`       // sqldb: directory containing staging SQL queries
	Host             string                 `yaml:"host"`              // sftp: hostname or IP
	Port             int                    `yaml:"port"`              // sftp: port, default 22
	Username         string                 `yaml:"username"`          // sftp: login username
	KeyFile          string                 `yaml:"key_file"`          // sftp: path to SSH private key file
	RemoteDir        string                 `yaml:"remote_dir"`        // sftp: remote directory to download files from
	Endpoints        []EndpointConfig       `yaml:"endpoints"`         // luscii: list of API endpoints to fetch
	JSONOptions      map[string]interface{} `yaml:"json_options"`      // local/sftp: per-file JSON flattening config
	URL              string                 `yaml:"url"`               // git: repository URL; cibg: publications page (default Farmatec actuele-publicaties)
	Ref              string                 `yaml:"ref"`               // git: branch or tag; empty = remote default branch
	TokenEnv         string                 `yaml:"token_env"`         // git: env var holding an access token (private repos)
	CacheDir         string                 `yaml:"cache_dir"`         // git: checkout directory, default .cache/sources/<name>; nza, cibg: where downloaded zips are kept (same default)
	Load             *bool                  `yaml:"load"`              // load into staging; default true, except for git. Set false for a local dir that only holds files
	Pool             PoolConfig             `yaml:"pool"`              // sqldb: connection pool used when the FHIR API server queries this source directly (-data-source)
	Tables           []TableConfig          `yaml:"tables"`            // nza: the pinned NZa tables, see internal/source/nza
}

// LoadsData reports whether the source is loaded into the staging database. Sources that only
// provide files (queries, terminology) are not, and have no per-source query conventions either.
func (sc SourceConfig) LoadsData() bool {
	if sc.Load != nil {
		return *sc.Load
	}
	return sc.Type != "git"
}

// EffectiveLogLevel returns the log level to use, applying the smart default:
// dev → debug, prod → info (unless explicitly overridden).
func (c *Config) EffectiveLogLevel() string {
	if c.LogLevel != "" {
		return c.LogLevel
	}
	if c.Environment == "dev" {
		return "debug"
	}
	return "info"
}

type StagingConfig struct {
	Database   string              `yaml:"database"`        // sqlite (default) | postgres | sqlserver
	Driver     string              `yaml:"driver"`          // sqlite driver: "sqlite" (modernc, pure Go) or "sqlite3" (mattn, CGO)
	Path       string              `yaml:"path"`            // sqlite: file path; omit or "" for in-memory (default)
	Connection string              `yaml:"connection"`      // postgres/sqlserver: full connection string
	Files      *StagingFilesConfig `yaml:"files,omitempty"` // optional: also write staging data to files
	Pool       PoolConfig          `yaml:"pool"`            // optional: connection pool used when the FHIR API server queries the staging database
}

// StagingFilesConfig enables writing staging data to flat CSV files and hierarchical JSON files
// alongside (or instead of) the staging database.
// Incremental runs append new CSV rows and merge JSON records by ID field.
type StagingFilesConfig struct {
	Dir    string `yaml:"dir"`     // local directory for flat CSVs (one file per table)
	RawDir string `yaml:"raw_dir"` // local directory for hierarchical JSON (defaults to Dir if empty)
	// Future: Azure blob storage support
	// Azure *AzureStorageConfig `yaml:"azure,omitempty"`
}

// StagingPath returns the SQLite path to use.
// Empty string means in-memory (":memory:"), which is the default.
func (sc *StagingConfig) StagingPath() string {
	if sc.Path == "" {
		return ":memory:"
	}
	return sc.Path
}

// SQLiteDriver returns the configured driver name, defaulting to "sqlite" (pure Go, no CGO).
func (sc *StagingConfig) SQLiteDriver() string {
	if sc.Driver != "" {
		return sc.Driver
	}
	return "sqlite"
}

// OutputConfig selects the output destination via Type ("local" or "datalake").
type OutputConfig struct {
	Format   string            `yaml:"format"` // json, ndjson, pretty
	Type     string            `yaml:"type"`   // "local" (default) or "datalake"
	Local    LocalOutputConfig `yaml:"local"`
	DataLake *DataLakeConfig   `yaml:"datalake,omitempty"`
	Findings FindingsConfig    `yaml:"findings"`
}

// FindingsConfig says where data-quality findings (internal/findings) are
// written: one findings-<runID>.jsonl file per run, apart from the application
// log, for dashboards to read.
type FindingsConfig struct {
	Dir string `yaml:"dir"` // default: <output.local.dir>/findings, a folder the run archiver leaves alone

	// FlushEvery is how often the API server writes the findings that plain searches collected (a
	// Group $export writes its own when it ends): "30s" by default, "off" to write only with exports.
	FlushEvery string `yaml:"flushEvery"`

	// IncludeResources stores the full resource of each example finding, so the dashboard can show
	// it on hover. Off by default: the findings file then holds real (not de-identified) data.
	IncludeResources bool `yaml:"includeResources"`

	// Profile counts the values of every element while the conversion queries run, so the dashboard can
	// show what the source delivered (before concept maps). Reads the rows the converter reads anyway:
	// it adds no queries, only counting work per cell, so it is off by default.
	Profile ProfileConfig `yaml:"profile"`
}

// ProfileConfig tunes the value profile (output.findings.profile).
type ProfileConfig struct {
	Enabled     bool     `yaml:"enabled"`
	MaxDistinct int      `yaml:"maxDistinct"` // list values only for elements with at most this many distinct values (default 30)
	Skip        []string `yaml:"skip"`        // elements never listed value by value: FHIR path or last segment, * and ? wildcards
}

// FindingsFlushEvery returns the interval of the API server's periodic findings flush, 0 when it is off.
func (o OutputConfig) FindingsFlushEvery() (time.Duration, error) {
	switch v := strings.TrimSpace(o.Findings.FlushEvery); strings.ToLower(v) {
	case "":
		return 30 * time.Second, nil
	case "off", "false", "never":
		return 0, nil
	default:
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			return 0, fmt.Errorf("output.findings.flushEvery %q: want a duration such as 30s, or off", v)
		}
		return d, nil
	}
}

// FindingsDir returns the directory for findings files, relative to the repo
// root unless absolute.
func (o OutputConfig) FindingsDir() string {
	if o.Findings.Dir != "" {
		return o.Findings.Dir
	}
	return filepath.Join(o.Local.Dir, "findings")
}

type LocalOutputConfig struct {
	Dir          string `yaml:"dir"`          // Output directory
	UseTimestamp bool   `yaml:"useTimestamp"` // Create timestamped subdirectories (default: true)
	ArchiveCount int    `yaml:"archiveCount"` // Number of previous runs to keep in archive (0 = keep all, default: 5)
}

// DataLakeConfig configures a data gateway endpoint (e.g. dls-t.hips.santeon.nl).
type DataLakeConfig struct {
	URL            string `yaml:"url"`
	Path           string `yaml:"path"`
	ClientID       string `yaml:"clientId"`
	Certificate    string `yaml:"certificate"`
	CertificateKey string `yaml:"certificateKey"`
}

// LoadConfig loads configuration from a YAML file, resolving environment variables.
// Use ${ENV_VAR_NAME} in the YAML to reference environment variables.
// A .env file co-located with the config file is loaded automatically.
func LoadConfig(filePath string) (*Config, error) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}

	_ = godotenv.Load(filepath.Join(filepath.Dir(filePath), ".env"))

	if err := validateEnvVars(data); err != nil {
		return nil, fmt.Errorf("config validation failed: %w", err)
	}

	resolvedData, err := resolveEnvVars(data)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve environment variables: %w", err)
	}

	cfg := &Config{
		Staging: StagingConfig{Database: "sqlite"},
		Output: OutputConfig{
			Format: "json",
			Type:   "local",
			Local:  LocalOutputConfig{Dir: "output", UseTimestamp: true, ArchiveCount: 5},
		},
	}

	if err := yaml.Unmarshal(resolvedData, cfg); err != nil {
		return nil, fmt.Errorf("failed to parse config file: %w", err)
	}
	return cfg, nil
}

// NewStagingDB opens a staging database connection from the given config.
// The caller is responsible for blank-importing the required driver:
//
//	SQLite:     _ "modernc.org/sqlite"
//	PostgreSQL: _ "github.com/lib/pq"
//	SQL Server: _ "github.com/microsoft/go-mssqldb"
func NewStagingDB(cfg *Config) (*sqlx.DB, error) {
	switch cfg.Staging.Database {
	case "", "sqlite":
		dbPath := cfg.Staging.StagingPath()
		if dbPath != ":memory:" {
			if dir := filepath.Dir(dbPath); dir != "." && dir != "" {
				if err := os.MkdirAll(dir, 0755); err != nil {
					return nil, fmt.Errorf("create staging dir: %w", err)
				}
			}
		}
		driver := cfg.Staging.SQLiteDriver()
		return sqlx.Connect(driver, sqliteDSN(driver, dbPath))
	case "postgres":
		return sqlx.Connect("postgres", cfg.Staging.Connection)
	case "sqlserver":
		return sqlx.Connect("sqlserver", cfg.Staging.Connection)
	default:
		return nil, fmt.Errorf("unsupported staging database: %s", cfg.Staging.Database)
	}
}

func resolveEnvVars(data []byte) ([]byte, error) {
	re := regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)
	result := re.ReplaceAllStringFunc(string(data), func(match string) string {
		varName := match[2 : len(match)-1]
		if value, exists := os.LookupEnv(varName); exists {
			return value
		}
		return match
	})
	return []byte(result), nil
}

func validateEnvVars(data []byte) error {
	re := regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)
	var missing []string
	for _, line := range strings.Split(string(data), "\n") {
		for _, match := range re.FindAllStringSubmatch(stripYAMLComment(line), -1) {
			if _, exists := os.LookupEnv(match[1]); !exists {
				missing = append(missing, match[1])
			}
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("missing required environment variables: %s", strings.Join(missing, ", "))
	}
	return nil
}

// stripYAMLComment returns the line with any trailing "# ..." comment removed,
// ignoring '#' characters that appear inside single- or double-quoted strings.
func stripYAMLComment(line string) string {
	inSingle, inDouble := false, false
	for i, r := range line {
		switch r {
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case '#':
			if !inSingle && !inDouble {
				return line[:i]
			}
		}
	}
	return line
}

// sqliteDSN adds write-friendly settings to the DSN of a SQLite *file*.
//
// The loaders insert one row per statement, and SQLite's defaults commit (and
// fsync) every one of them: loading tens of thousands of rows took minutes.
// WAL with synchronous=NORMAL drops the per-commit fsync, and also lets the
// FHIR API read while a load writes. That is safe here: the staging database
// holds nothing that cannot be rebuilt by loading the sources again. An
// in-memory database needs none of this and is returned as is, and so is a
// DSN that already carries its own settings.
func sqliteDSN(driver, path string) string {
	if path == ":memory:" || strings.Contains(path, "?") {
		return path
	}
	switch driver {
	case "sqlite3": // mattn
		return path + "?_journal_mode=WAL&_synchronous=NORMAL&_busy_timeout=5000"
	default: // modernc
		return path + "?_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=busy_timeout(5000)"
	}
}
