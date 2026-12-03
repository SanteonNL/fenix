// Package config is the public entry point for loading FENIX sources from
// another module (such as an ETL pipeline that runs FENIX as a library): it
// loads a FENIX config.yaml and fills a staging database with its sources.
//
// The implementation lives in internal/config. This package only re-exports
// what other modules use, so FENIX can change its internals without breaking
// them. Import the source types a config uses for their side effect, e.g.
//
//	_ "github.com/SanteonNL/fenix/source/sftp"
package config

import (
	"context"

	internalconfig "github.com/SanteonNL/fenix/internal/config"
	"github.com/jmoiron/sqlx"
	"github.com/rs/zerolog"
)

// Config is a parsed FENIX config.yaml.
type Config = internalconfig.Config

// SourcesConfig holds the sources of a config, by name.
type SourcesConfig = internalconfig.SourcesConfig

// SourceConfig is one source of a config.
type SourceConfig = internalconfig.SourceConfig

// StagingConfig is the staging database of a config.
type StagingConfig = internalconfig.StagingConfig

// LoadConfig reads and validates a FENIX config.yaml, resolving environment
// variables in it.
func LoadConfig(filePath string) (*Config, error) {
	return internalconfig.LoadConfig(filePath)
}

// NewStagingDB opens the staging database a config names.
func NewStagingDB(cfg *Config) (*sqlx.DB, error) {
	return internalconfig.NewStagingDB(cfg)
}

// WatermarkPath is the file that keeps the incremental-load watermarks of
// a config's sources.
func WatermarkPath(cfg *Config, repoRoot string) string {
	return internalconfig.WatermarkPath(cfg, repoRoot)
}

// LoadAllSources loads every source of cfg into db.
func LoadAllSources(ctx context.Context, db *sqlx.DB, cfg *Config, repoRoot string, watermarkPath string, log zerolog.Logger) error {
	return internalconfig.LoadAllSources(ctx, db, cfg, repoRoot, watermarkPath, log)
}
