// Package luscii is the source type `api` with `application: luscii`: it fetches the tables
// in a source's `tables` block from the Luscii REST API.
//
// The user only says which application it is and which data to fetch. What Fenix knows
// about the Luscii API is built in here: the address (DefaultBaseURL), logging in with the
// API key as a Bearer token, and paging through the results (models/luscii/client). Every
// run loads every table in full; incremental loading will be redesigned separately.
//
// For now Luscii is the only application of type api. A next application gets its own
// built-in settings, and the constructor chooses by `application`.
package luscii

import (
	"context"
	"fmt"
	"strings"

	lusciiclient "github.com/SanteonNL/fenix/models/luscii/client"
	"github.com/SanteonNL/fenix/source"
	"github.com/SanteonNL/fenix/source/local"
	"github.com/jmoiron/sqlx"
	"github.com/rs/zerolog"
)

// DefaultBaseURL is the address of the Luscii API, used when the config gives no base_url.
const DefaultBaseURL = "https://vitalsapi.luscii.com"

// knownApplications are the values of `application` that type api supports.
var knownApplications = []string{"luscii"}

// Source loads Luscii API data into the staging database via the shared Loader.
type Source struct {
	name       string
	baseURL    string
	apiKey     string
	tables     []local.TopTable
	fileWriter source.FileWriter
	log        zerolog.Logger
}

// SetFileWriter configures file-based staging output alongside the database.
func (s *Source) SetFileWriter(w source.FileWriter) {
	s.fileWriter = w
}

// New creates a Luscii source. Build tables with local.BuildTables(specs, local.FromEndpoint).
func New(name, baseURL, apiKey string, tables []local.TopTable, log zerolog.Logger) *Source {
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	return &Source{name: name, baseURL: baseURL, apiKey: apiKey, tables: tables, log: log}
}

// Load fetches every table from its endpoint, loads it in full and ends with an overview per
// table. A table that fails is logged; the other tables still load.
func (s *Source) Load(_ context.Context, db *sqlx.DB) error {
	client := lusciiclient.New(s.baseURL, s.apiKey)
	loader := local.NewLoader(s.name, s.fileWriter, s.log)

	outcomes := make([]local.TableOutcome, 0, len(s.tables))
	for _, table := range s.tables {
		outcome := local.TableOutcome{Table: table.Name}
		s.log.Info().Str("source", s.name).Str("endpoint", table.Endpoint).Str("table", table.Name).Msg("luscii: fetching")
		records, err := client.FetchAll(table.Endpoint, lusciiclient.FetchParams{})
		switch {
		case err != nil:
			s.log.Error().Err(err).Str("source", s.name).Str("endpoint", table.Endpoint).Msg("luscii: fetch failed")
			outcome.Status = "fetch from " + table.Endpoint + " failed, see the error above"
		case len(records) == 0:
			s.log.Warn().Str("source", s.name).Str("endpoint", table.Endpoint).Str("table", table.Name).Msg("luscii: no records returned, table not loaded")
			outcome.Status = "not loaded, " + table.Endpoint + " returned no records"
		default:
			if loadErr := loader.Load(db, table.Name, records, table.Config, false); loadErr != nil {
				s.log.Error().Err(loadErr).Str("source", s.name).Str("table", table.Name).Msg("luscii: load failed")
				outcome.Status = "failed, see the error above"
			} else {
				outcome.Status = fmt.Sprintf("loaded, %d rows", len(records))
			}
		}
		outcomes = append(outcomes, outcome)
	}
	local.LogRunSummary(s.log, s.name, outcomes)
	return nil
}

// constructor builds a source of type api from the registry config.
func constructor(name string, config map[string]any, log zerolog.Logger) (source.Source, error) {
	application, _ := config["application"].(string)
	if application != "luscii" {
		return nil, fmt.Errorf("api source %q: unknown application %q; known applications: %s",
			name, application, strings.Join(knownApplications, ", "))
	}
	apiKey, _ := config["api_key"].(string)
	if apiKey == "" {
		return nil, fmt.Errorf("api source %q: missing 'api_key'", name)
	}
	baseURL, _ := config["base_url"].(string)

	specs, _ := config["tables"].([]source.TableSpec)
	tables, err := local.BuildTables(specs, local.FromEndpoint)
	if err != nil {
		return nil, fmt.Errorf("api source %q: %w", name, err)
	}
	return New(name, baseURL, apiKey, tables, log), nil
}

func init() {
	source.Register("api", constructor)
}
