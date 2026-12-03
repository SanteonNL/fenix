package fhirserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/SanteonNL/fenix/internal/conformance"
	"github.com/SanteonNL/fenix/internal/converter"
	"github.com/SanteonNL/fenix/internal/datasets"
	"github.com/SanteonNL/fenix/internal/deident"
	"github.com/SanteonNL/fenix/internal/models/fhir"
	"github.com/SanteonNL/fenix/internal/patientnumbers"
	"github.com/SanteonNL/fenix/internal/querycompiler"
	"github.com/google/uuid"
	"github.com/rs/zerolog"
)

// Server serves FHIR search requests by compiling SQL via the query compiler
// and converting the results using the fenix FHIRConverter.
//
// Endpoint: GET /r4/{resourceType}?<fhir-params>
// Response: FHIR Bundle (searchset)
type Server struct {
	compiler  *querycompiler.Compiler
	converter *converter.FHIRConverter
	source    string
	groupID   string
	outputDir string // if non-empty, compiled queries are written here
	log       zerolog.Logger

	findingsDir string                            // if non-empty, data findings are written here when an export ends (SetFindingsDir)
	profile     *converter.ProfileService         // set when there is no converter (NewToolsServer)
	obsDefs     *converter.ObservationDefinitions // likewise

	conceptMapsDir string                       // directory of FHIR ConceptMap .json files served/edited by the /conceptmaps UI
	conceptMapSvc  *converter.ConceptMapService // reloaded in place whenever the editor saves/deletes a file

	conformance *conformance.Store // conformance resources served under /r4/<type> and used by :in / :not-in; nil serves none (SetConformance)

	deidentRuleset *deident.Ruleset // nil disables de-identification entirely
	deidentKey     []byte

	groupsMu      sync.RWMutex
	groups        map[string]*fhir.Group // Bulk Export Group definitions posted via POST /r4/Group, keyed by id
	groupDatasets map[string]string      // Group id -> dataset id, for Groups posted as a dataset's cohort (see SetDatasets)

	datasets *datasets.Catalog // dataset definitions of the loaded packages; nil checks no exports against them

	exportsMu sync.RWMutex
	exports   map[string]*exportJob // $export jobs kicked off via POST /r4/Group/{id}/$export, keyed by job id

	exportExpiryOnce sync.Once // starts the removal of expired exports (see startExportExpiry)

	// exportGate, when set, is called as an export run starts; tests use it to
	// hold a run while they look at its in-progress state.
	exportGate func()

	exportBatchSize int // patients per export batch; 0 = defaultExportBatchSize
	exportWorkers   int // export batches in flight at once; 0 = defaultExportWorkers
}

// New creates a Server.
//   - compiler       query compiler initialised with config/queries and the repo root
//   - conv           FHIRConverter already wired to the staging/source database
//   - source         source name from config/queries/sources/ (e.g. "hix-test")
//   - groupID        optional group override (e.g. "geboortezorg-2024"), empty for none
//   - outputDir      directory to write compiled queries into; empty disables writing
//   - deidentRuleset the effective de-identification ruleset to apply to every
//     response, or nil to disable de-identification (existing behaviour)
//   - deidentKey     the HMAC key backing deidentRuleset; ignored when deidentRuleset is nil
//   - conceptMapsDir directory of FHIR ConceptMap .json files backing the /conceptmaps editor UI;
//     empty disables the editor's API routes (list/get/save/delete still 404-free but inert)
//   - conceptMapSvc  the same ConceptMapService instance conv's FHIRConverter was built with,
//     so edits made through the UI take effect on the next request without a restart
func New(compiler *querycompiler.Compiler, conv *converter.FHIRConverter, source, groupID, outputDir string, deidentRuleset *deident.Ruleset, deidentKey []byte, conceptMapsDir string, conceptMapSvc *converter.ConceptMapService, log zerolog.Logger) *Server {
	compiler.SetParamTranslator(conv.SourceCodes)
	return &Server{
		compiler:       compiler,
		converter:      conv,
		source:         source,
		groupID:        groupID,
		outputDir:      outputDir,
		deidentRuleset: deidentRuleset,
		deidentKey:     deidentKey,
		conceptMapsDir: conceptMapsDir,
		conceptMapSvc:  conceptMapSvc,
		log:            log,
		groups:         make(map[string]*fhir.Group),
		groupDatasets:  make(map[string]string),
		exports:        make(map[string]*exportJob),
	}
}

// SetExportTuning sets how Group $export splits its work: patients per batch
// and batches in flight at once. 0 keeps the default. Call before serving.
func (s *Server) SetExportTuning(batchSize, workers int) {
	s.exportBatchSize, s.exportWorkers = batchSize, workers
}

// SetFindingsDir makes every $export write the data findings collected by the
// converter (see converter.SetFindings) to dir when it ends, as
// findings-<jobId>.jsonl. "" (the default) writes none. Findings of exports
// that run at the same time share the converter's collector, so whichever job
// ends first writes them all. Call before serving.
func (s *Server) SetFindingsDir(dir string) { s.findingsDir = dir }

// FlushFindingsEvery writes the findings that plain searches collect, every interval, as one run per
// server session (query "API server (searches)"). A Group $export writes its own findings when it ends and
// takes whatever has piled up with it. Nothing is written while the collector is empty. Call before serving.
func (s *Server) FlushFindingsEvery(every time.Duration) {
	if s.findingsDir == "" || every <= 0 {
		return
	}
	runID := "serve-" + time.Now().Format("20060102_150405")
	go func() {
		for range time.Tick(every) {
			s.flushFindings(runID, SearchesQuery, "")
		}
	}()
}

// SearchesQuery names the findings of plain searches on the API server.
const SearchesQuery = "API server (searches)"

// flushFindings writes the collected findings under the given run id; dataset
// is the name the dashboard shows the run under ("" = derived from the query).
func (s *Server) flushFindings(runID, query, dataset string) {
	if s.findingsDir == "" {
		return
	}
	if _, err := s.converter.FlushFindingsAs(s.findingsDir, runID, s.source, query, dataset); err != nil {
		s.log.Warn().Err(err).Str("jobId", runID).Msg("Failed to write data findings")
	}
}

// Handler returns an http.Handler for the FHIR API.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/r4/", s.handleSearch)
	s.mountTools(mux)
	return mux
}

// mountTools registers the ConceptMap editor and, when a findings directory is
// set, the findings dashboard and its API.
func (s *Server) mountTools(mux *http.ServeMux) {
	mux.HandleFunc("/conceptmaps", s.handleConceptMapsUI)
	mux.HandleFunc("/conceptmaps/", s.handleConceptMapsUI)
	mux.HandleFunc("/api/conceptmaps", s.handleConceptMapsAPI)
	mux.HandleFunc("/api/conceptmaps/", s.handleConceptMapsAPI)
	mux.HandleFunc("/api/valuesets", s.handleValueSet)
	mux.HandleFunc("/terminology", s.handleTerminologyUI)
	mux.HandleFunc("/api/terminology", s.handleTerminologyList)
	mux.HandleFunc("/api/terminology/resource", s.handleTerminologyResource)
	if s.findingsDir != "" {
		(&findingsAPI{dir: s.findingsDir, maps: s.conceptMapSvc, profile: s.profileService, defs: s.observationDefinitions}).mount(mux)
	}
}

// observationDefinitions is what the converter checks Observation values against, or the set given to NewToolsServer.
func (s *Server) observationDefinitions() *converter.ObservationDefinitions {
	if s.obsDefs != nil {
		return s.obsDefs
	}
	if s.converter != nil {
		return s.converter.ObservationDefinitions()
	}
	return nil
}

// profileService is the profile the converter validates against, or the one given to NewToolsServer.
func (s *Server) profileService() *converter.ProfileService {
	if s.profile != nil {
		return s.profile
	}
	if s.converter != nil {
		return s.converter.Profile()
	}
	return nil
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	// Extract path segments from /r4/{resourceType}[/{id}[/$export]], or the
	// special /r4/$export-status/{jobId} and /r4/$export-files/{jobId}/{file}
	// paths a kicked-off export's Content-Location/manifest point at.
	rest := strings.TrimPrefix(r.URL.Path, "/r4/")
	segments := strings.Split(rest, "/")
	resourceType := segments[0]
	if resourceType == "" {
		fhirError(w, "missing resource type in path", http.StatusBadRequest)
		return
	}

	if conformance.Serves(resourceType) {
		s.handleConformance(w, r, resourceType, segments[1:])
		return
	}

	switch resourceType {
	case "Group":
		// Group has its own lifecycle (POST to define, GET to dynamically
		// resolve membership, POST .../$export to bulk-export its members)
		// instead of the GET-only search below — see group.go/export.go.
		switch len(segments) {
		case 1:
			s.handleGroup(w, r, "")
		case 2:
			s.handleGroup(w, r, segments[1])
		case 3:
			if segments[2] != "$export" {
				fhirError(w, "not found", http.StatusNotFound)
				return
			}
			s.handleGroupExport(w, r, segments[1])
		default:
			fhirError(w, "not found", http.StatusNotFound)
		}
		return
	case "$export-status":
		if len(segments) != 2 {
			fhirError(w, "not found", http.StatusNotFound)
			return
		}
		s.handleExportStatus(w, r, segments[1])
		return
	case "$export-files":
		if len(segments) != 3 {
			fhirError(w, "not found", http.StatusNotFound)
			return
		}
		s.handleExportFile(w, segments[1], segments[2])
		return
	}

	if r.Method != http.MethodGet {
		fhirError(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	fhirParams, err := singleValuedParams(r.URL.Query())
	if err != nil {
		fhirError(w, err.Error(), http.StatusBadRequest)
		return
	}

	switch {
	case len(segments) == 1 || (len(segments) == 2 && segments[1] == ""):
		s.serveSearch(w, r, resourceType, fhirParams)
	case len(segments) == 2:
		s.serveRead(r.Context(), w, resourceType, segments[1], fhirParams)
	default:
		fhirError(w, "not found", http.StatusNotFound)
	}
}

// repeatedSearchParamError refuses a parameter given more than once. FENIX
// reads one value per parameter, so honouring only the first of
// "date=ge2020&date=le2021" would release more than was asked for. It names
// the parameter only, never its values.
type repeatedSearchParamError struct {
	parameter string
}

func (e repeatedSearchParamError) Error() string {
	return fmt.Sprintf("parameter %q is given more than once; combine the values in one parameter where FHIR allows it", e.parameter)
}

// singleValuedParams turns a query string into one value per parameter,
// refusing a parameter that is repeated.
func singleValuedParams(query url.Values) (map[string]string, error) {
	params := make(map[string]string, len(query))
	for _, name := range slices.Sorted(maps.Keys(query)) {
		values := query[name]
		if len(values) > 1 {
			return nil, repeatedSearchParamError{parameter: name}
		}
		if len(values) == 1 {
			params[name] = values[0]
		}
	}
	return params, nil
}

// searchErrorStatus is the HTTP status for a failed search: 400 when the
// request itself is refused, 500 for anything else.
func searchErrorStatus(err error) int {
	var unsupported unsupportedSearchParamError
	var repeated repeatedSearchParamError
	if errors.As(err, &unsupported) || errors.As(err, &repeated) {
		return http.StatusBadRequest
	}
	return http.StatusInternalServerError
}

// serveSearch answers GET /r4/{resourceType}?<params> with a searchset Bundle.
func (s *Server) serveSearch(w http.ResponseWriter, r *http.Request, resourceType string, fhirParams map[string]string) {
	// _count / _offset page the result; they are not search params, so they
	// must not reach the query compiler or the in-Go param filter.
	count, offset, err := parsePaging(fhirParams)
	if err != nil {
		fhirError(w, err.Error(), http.StatusBadRequest)
		return
	}
	delete(fhirParams, "_count")
	delete(fhirParams, "_offset")

	// Only the parameter names: their values (patient=, identifier=,
	// birthdate=) can identify a patient.
	s.log.Info().
		Str("resourceType", resourceType).
		Str("source", s.source).
		Strs("params", slices.Sorted(maps.Keys(fhirParams))).
		Msg("FHIR search request")

	resources, total, found, err := s.findResources(r.Context(), resourceType, fhirParams, offset, count)
	if err != nil {
		s.log.Error().Err(err).Str("resourceType", resourceType).Msg("FHIR search failed")
		fhirError(w, err.Error(), searchErrorStatus(err))
		return
	}
	if !found {
		fhirError(w, fmt.Sprintf("no queries configured for resource type %q in source %q", resourceType, s.source), http.StatusNotFound)
		return
	}

	resources, err = s.releaseResources(resourceType, resources, splitElements(fhirParams["_elements"]))
	if err != nil {
		s.log.Error().Err(err).Str("resourceType", resourceType).Msg("De-identification failed")
		fhirError(w, fmt.Sprintf("de-identification failed: %v", err), http.StatusUnprocessableEntity)
		return
	}

	// Wrap in a FHIR Bundle (searchset)
	entries := make([]map[string]interface{}, len(resources))
	for i, res := range resources {
		entries[i] = map[string]interface{}{"resource": res}
	}
	bundle := map[string]interface{}{
		"resourceType": "Bundle",
		"type":         "searchset",
		"total":        total,
		"entry":        entries,
	}
	if count > 0 {
		bundle["link"] = pagingLinks(r.URL, offset, count, total)
	}

	w.Header().Set("Content-Type", "application/fhir+json")
	if err := json.NewEncoder(w).Encode(bundle); err != nil {
		s.log.Error().Err(err).Msg("Failed to encode bundle")
	}
}

// readParams are the query parameters a read (GET /r4/{resourceType}/{id}) accepts.
var readParams = map[string]bool{"_elements": true}

// serveRead answers GET /r4/{resourceType}/{id} with that one resource, or a
// 404. It is a search on _id, so it is narrowed, de-identified and trimmed
// exactly like a search.
func (s *Server) serveRead(ctx context.Context, w http.ResponseWriter, resourceType, id string, queryParams map[string]string) {
	for name := range queryParams {
		if !readParams[name] {
			fhirError(w, fmt.Sprintf("parameter %q is not supported on a read", name), http.StatusBadRequest)
			return
		}
	}
	if !resourceIDPattern.MatchString(id) {
		fhirError(w, "the resource id is not a valid FHIR id", http.StatusBadRequest)
		return
	}
	fhirParams := maps.Clone(queryParams)
	fhirParams[resourceIDParam] = id

	s.log.Info().
		Str("resourceType", resourceType).
		Str("source", s.source).
		Msg("FHIR read request")

	resources, _, found, err := s.findResources(ctx, resourceType, fhirParams, 0, 0)
	if err != nil {
		s.log.Error().Err(err).Str("resourceType", resourceType).Msg("FHIR read failed")
		fhirError(w, err.Error(), searchErrorStatus(err))
		return
	}
	if !found {
		fhirError(w, fmt.Sprintf("no queries configured for resource type %q in source %q", resourceType, s.source), http.StatusNotFound)
		return
	}
	switch len(resources) {
	case 0:
		fhirError(w, fmt.Sprintf("%s not found", resourceType), http.StatusNotFound)
		return
	case 1:
	default:
		s.log.Error().Str("resourceType", resourceType).Int("matches", len(resources)).Msg("FHIR read matched more than one resource")
		fhirError(w, "the id matches more than one resource", http.StatusInternalServerError)
		return
	}

	resources, err = s.releaseResources(resourceType, resources, splitElements(fhirParams["_elements"]))
	if err != nil {
		s.log.Error().Err(err).Str("resourceType", resourceType).Msg("De-identification failed")
		fhirError(w, fmt.Sprintf("de-identification failed: %v", err), http.StatusUnprocessableEntity)
		return
	}

	w.Header().Set("Content-Type", "application/fhir+json")
	if err := json.NewEncoder(w).Encode(resources[0]); err != nil {
		s.log.Error().Err(err).Msg("Failed to encode resource")
	}
}

// resourceIDPattern is the FHIR id datatype. Holding a read to it also keeps
// the id a single token value: it cannot carry a ',' or '|' that would turn
// the _id search into several values or a system|code pair.
var resourceIDPattern = regexp.MustCompile(`^[A-Za-z0-9\-.]{1,64}$`)

// findResources runs a search for one page (count > 0) or the whole result,
// following the DSG patient-number strategy: a search for one patient also
// looks under that patient's old numbers, and old numbers lead to the one
// active number. total is the number of matches over all pages.
func (s *Server) findResources(ctx context.Context, resourceType string, fhirParams map[string]string, offset, count int) (resources []interface{}, total int, found bool, err error) {
	patientNumbers, err := s.patientNumbers(ctx)
	if err != nil {
		return nil, 0, false, fmt.Errorf("failed to load patient numbers: %w", err)
	}
	searches := patientSearches(patientNumbers, resourceType, fhirParams)
	if len(searches) <= 1 {
		if count > 0 {
			resources, total, found, err = s.searchPage(ctx, resourceType, fhirParams, offset, count)
		} else {
			resources, found, err = s.searchContext(ctx, resourceType, fhirParams)
		}
		if err != nil {
			return nil, 0, found, err
		}
		resources = patientNumbers.UseActiveNumber(resources)
		if count == 0 {
			total = len(resources) // dropped old-number Patients no longer count
		}
		return resources, total, found, nil
	}
	for _, params := range searches {
		part, partFound, err := s.searchContext(ctx, resourceType, params)
		if err != nil {
			return nil, 0, found, err
		}
		found = found || partFound
		resources = append(resources, part...)
	}
	resources = patientNumbers.UseActiveNumber(resources)
	total = len(resources)
	if count > 0 {
		resources = slicePage(resources, offset, count)
	}
	return resources, total, found, nil
}

// releaseResources de-identifies resources when de-identification is
// configured, then trims them to the declared elements.
func (s *Server) releaseResources(resourceType string, resources []interface{}, declaredElements []string) ([]interface{}, error) {
	if s.deidentRuleset != nil {
		if err := s.deidentify(resourceType, resources, declaredElements); err != nil {
			return nil, err
		}
	}
	// De-identification only checks and transforms the elements _elements
	// asks for, so the rest must go: trimming is what releases only those.
	return trimElements(resourceType, resources, declaredElements), nil
}

// search compiles SQL for (resourceType, fhirParams) against s.source/s.groupID
// and converts the resulting rows to FHIR resources. found is false when the
// source has no queries configured for resourceType at all (distinct from a
// configured query that simply matched zero rows).
//
// Not every param in fhirParams necessarily narrowed the SQL above: only
// params listed in a query's `pushdown:` config (config/queries/sources/
// <source>/<source>.yaml) do. filterUnwiredParams is the backstop for the
// rest — it re-checks them against the converted resources in Go, so a
// param still filters correctly even before it's wired as pushdown.
func (s *Server) search(resourceType string, fhirParams map[string]string) (resources []interface{}, found bool, err error) {
	return s.searchContext(context.Background(), resourceType, fhirParams)
}

// searchContext is search whose database work is cancelled with ctx.
func (s *Server) searchContext(ctx context.Context, resourceType string, fhirParams map[string]string) (resources []interface{}, found bool, err error) {
	return s.searchInGroup(ctx, resourceType, fhirParams, searchOpts{})
}

// searchOpts are the extras of searchInGroup beyond the resource type and params.
type searchOpts struct {
	// membersSQL restricts the search in SQL to the patients it selects (see
	// querycompiler.Compiler.ResolveGroupMembersSQL); empty means no restriction.
	membersSQL string
	// queryDir is where compiled queries are written, or outputDir/compiled when empty.
	queryDir string
	// groupFile names the file holding the group query, for the header of each compiled query.
	groupFile string
	// skipWrite leaves the compiled queries unwritten — the same queries were
	// already written for an earlier batch of the same export.
	skipWrite bool
	// codesInGo leaves the token params (code, code:in, status, ...) out of the
	// SQL and filters on them in Go after conversion, so every coded row of the
	// selected patients is converted and validated: a source code that no concept
	// map translates still gets its FX-DATA-02x finding, instead of being dropped
	// unseen by the SQL. Costs converting the rows the filter then discards.
	codesInGo bool
}

// splitCodeParams splits fhirParams into the params that stay in SQL and the
// token params that are filtered in Go only (see searchOpts.codesInGo). A
// token param with a modifier the Go filter does not evaluate stays in SQL.
func (s *Server) splitCodeParams(resourceType string, fhirParams map[string]string) (sqlParams map[string]string, inGo map[string]bool) {
	sqlParams = make(map[string]string, len(fhirParams))
	inGo = map[string]bool{}
	for code, value := range fhirParams {
		base, modifier, _ := strings.Cut(code, ":")
		if _, _, _, chained := chainedParam(code); !chained && (modifier == "" || valueSetModifiers[modifier]) {
			if _, paramType, ok := s.compiler.SearchParamField(resourceType, base); ok && paramType == "token" {
				inGo[code] = true
				continue
			}
		}
		sqlParams[code] = value
	}
	return sqlParams, inGo
}

// searchInGroup is search, optionally restricted to a group's patients (see searchOpts).
func (s *Server) searchInGroup(ctx context.Context, resourceType string, fhirParams map[string]string, o searchOpts) (resources []interface{}, found bool, err error) {
	sqlParams, inGo := fhirParams, map[string]bool(nil)
	if o.codesInGo {
		if err := s.checkSearchParams(resourceType, fhirParams); err != nil { // the Go-only params are checked too
			return nil, false, err
		}
		sqlParams, inGo = s.splitCodeParams(resourceType, fhirParams)
	}
	rendered, err := s.render(resourceType, sqlParams, o.membersSQL)
	if err != nil {
		return nil, false, err
	}
	if len(rendered) == 0 {
		return nil, false, nil
	}

	// Write each rendered query to the output folder for inspection
	if !o.skipWrite {
		queryDir := o.queryDir
		if queryDir == "" && s.outputDir != "" {
			queryDir = filepath.Join(s.outputDir, "compiled")
		}
		s.writeCompiledQueries(queryDir, resourceType, rendered, o.groupFile)
	}

	resources, err = s.convertRenderedExcept(ctx, resourceType, fhirParams, rendered, inGo)
	return resources, true, err
}

// render compiles the queries for (resourceType, fhirParams), restricted to membersSQL when set.
func (s *Server) render(resourceType string, fhirParams map[string]string, membersSQL string) ([]querycompiler.RenderedQuery, error) {
	if err := s.checkSearchParams(resourceType, fhirParams); err != nil {
		return nil, err
	}
	var rendered []querycompiler.RenderedQuery
	var err error
	if membersSQL == "" {
		rendered, err = s.compiler.Resolve(s.source, s.groupID, resourceType, fhirParams)
	} else {
		rendered, err = s.compiler.ResolveInGroup(s.source, s.groupID, resourceType, fhirParams, membersSQL)
	}
	if err != nil {
		return nil, fmt.Errorf("query resolution failed: %w", err)
	}
	return rendered, nil
}

// convertRendered runs rendered, converts the rows to FHIR resources, and
// applies the in-Go filter for params SQL did not narrow (see search).
func (s *Server) convertRendered(ctx context.Context, resourceType string, fhirParams map[string]string, rendered []querycompiler.RenderedQuery) ([]interface{}, error) {
	return s.convertRenderedExcept(ctx, resourceType, fhirParams, rendered, nil)
}

// convertRenderedExcept is convertRendered for SQL that was rendered without
// the params in notInSQL: those are filtered in Go even when the query could
// push them down.
func (s *Server) convertRenderedExcept(ctx context.Context, resourceType string, fhirParams map[string]string, rendered []querycompiler.RenderedQuery, notInSQL map[string]bool) ([]interface{}, error) {
	// Join all rendered queries into one multi-statement SQL string.
	// ConvertSQL handles ";" as statement separator, so results from all queries
	// are merged into a single resource map keyed by resource_id.
	sqlParts := make([]string, len(rendered))
	for i, rq := range rendered {
		sqlParts[i] = rq.SQL
	}
	combinedSQL := strings.Join(sqlParts, ";\n")

	resources, err := s.converter.ConvertSQLContext(ctx, combinedSQL)
	if err != nil {
		return nil, fmt.Errorf("conversion failed: %w", err)
	}

	pushed := s.sqlPushedCodes(resourceType, fhirParams)
	for code := range notInSQL {
		delete(pushed, code)
	}
	return filterUnwiredParams(resourceType, fhirParams, pushed, resources, s.compiler.SearchParamField, s.filterDeps()), nil
}

// sqlPushedCodes are the params the SQL for (resourceType, fhirParams) really narrows on.
func (s *Server) sqlPushedCodes(resourceType string, fhirParams map[string]string) map[string]bool {
	pushed := s.compiler.PushdownCodes(s.source, resourceType)
	for code := range s.compiler.InexactParams(resourceType, fhirParams) {
		delete(pushed, code) // not applied in SQL (see InexactParams), so filter it in Go
	}
	return pushed
}

// searchPage is search for one page of the result: count resources from
// offset, in resource id order, with total the number of matches overall.
//
// When SQL narrows on every param, only the ids of the matches are read to
// pick the page, and then just the page's rows are fetched and converted — the
// cost follows the page size, not the table size. When a param can only be
// filtered in Go (see filterUnwiredParams) the page boundaries are not known
// until after conversion, so the whole result is converted and then sliced.
func (s *Server) searchPage(ctx context.Context, resourceType string, fhirParams map[string]string, offset, count int) (page []interface{}, total int, found bool, err error) {
	rendered, err := s.render(resourceType, fhirParams, "")
	if err != nil {
		return nil, 0, false, err
	}
	if len(rendered) == 0 {
		return nil, 0, false, nil
	}
	s.writeCompiledQueries(s.compiledDir(), resourceType, rendered, "")

	if hasUnwiredParams(resourceType, fhirParams, s.sqlPushedCodes(resourceType, fhirParams), s.compiler.SearchParamField) {
		all, err := s.convertRendered(ctx, resourceType, fhirParams, rendered)
		if err != nil {
			return nil, 0, true, err
		}
		return slicePage(all, offset, count), len(all), true, nil
	}

	seen := make(map[string]struct{})
	for _, rq := range rendered {
		idsSQL, ok := querycompiler.RootIDsSQL(rq)
		if !ok {
			continue
		}
		ids, err := s.converter.QueryStringsContext(ctx, idsSQL)
		if err != nil {
			return nil, 0, true, fmt.Errorf("listing %s ids: %w", resourceType, err)
		}
		for _, id := range ids {
			seen[id] = struct{}{}
		}
	}
	ids := make([]string, 0, len(seen))
	for id := range seen {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	total = len(ids)

	if offset >= total {
		return []interface{}{}, total, true, nil
	}
	pageIDs := ids[offset:min(offset+count, total)]

	restricted, err := querycompiler.RestrictToResources(rendered, pageIDs)
	if err != nil {
		return nil, 0, true, err
	}
	page, err = s.convertRendered(ctx, resourceType, fhirParams, restricted)
	return page, total, true, err
}

// compiledDir is where plain searches write their compiled queries ("" = nowhere).
func (s *Server) compiledDir() string {
	if s.outputDir == "" {
		return ""
	}
	return filepath.Join(s.outputDir, "compiled")
}

// patientNumbers loads the source's patient-number registry (DSG patient-id strategy, package
// patientnumbers) fresh from the source data. It returns nil when the source has no
// patient_numbers query configured, which every patientnumbers.Registry method treats as "no
// strategy". Like Group membership it is never cached.
func (s *Server) patientNumbers(ctx context.Context) (*patientnumbers.Registry, error) {
	if s.compiler == nil {
		return nil, nil
	}
	sql, ok, err := s.compiler.PatientNumbersSQL(s.source)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, nil
	}
	rows, err := s.converter.QueryRowsContext(ctx, sql)
	if err != nil {
		// The patient numbers are optional data: a source that didn't deliver
		// the file/table simply has no old numbers.
		if isMissingTable(err) {
			s.log.Warn().Err(err).Str("source", s.source).Msg("No patient numbers available; continuing without old-number mapping")
			return nil, nil
		}
		return nil, fmt.Errorf("running patient-number query: %w", err)
	}
	return patientnumbers.NewRegistry(rows), nil
}

// isMissingTable reports whether err says a table doesn't exist, in the
// wording of the supported staging databases (SQLite, PostgreSQL, SQL Server).
func isMissingTable(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "no such table") ||
		strings.Contains(msg, "invalid object name") ||
		(strings.Contains(msg, "relation") && strings.Contains(msg, "does not exist"))
}

// deidentify de-identifies resources (all of resourceType, per this
// handler's single-type search) in place against s.deidentRuleset, using a
// fresh per-request RunID so repeated requests aren't linkable to each
// other. rawElements is the request's own _elements query parameter, if
// any — FENIX has no notion of "an export" to declare elements against
// separately; the resource type and parameters actually posted to this
// endpoint are the only input de-identification needs.
//
// Known limitation: a reference to another resource type (e.g.
// Observation.subject) is hashed by its own id (deident.Deidentify), which
// only matches that other resource's own hashed id — from a *separate*
// request to /r4/{otherType} — if both requests share the same RunID. They
// don't: each request gets its own. $export (group.go/export.go) doesn't
// have this problem: one export job shares a single RunID across every
// resource type it returns, via deidentifyWithRunID below — same fix the
// CLI batch path already has (one RunID per CLI invocation, see
// cmd/fenix/main.go).
func (s *Server) deidentify(resourceType string, resources []interface{}, declaredElements []string) error {
	var elements map[string][]string
	if len(declaredElements) > 0 {
		elements = map[string][]string{resourceType: declaredElements}
	}
	return s.deidentifyWithRunID(resources, elements, uuid.NewString())
}

// deidentifyWithRunID is deidentify's shared core, taking an explicit RunID
// and a pre-built elements map (keyed by resourceType, so a caller — e.g.
// $export — can de-identify several resource types under one RunID and
// still restrict _elements per type).
//
// The caller must trim the resources afterwards with trimElements and the
// same declared elements: de-identification leaves the elements outside them
// as they are.
func (s *Server) deidentifyWithRunID(resources []interface{}, elements map[string][]string, runID string) error {
	deidResources := make([]deident.Resource, len(resources))
	for i, resource := range resources {
		resourceType, value, typed := converter.Unwrap(resource)
		if !typed {
			// Only the converter's typed resources are known to be checked
			// against the ruleset as a whole; anything else is refused, not released.
			return fmt.Errorf("resource %d of %d is not a typed FHIR resource and cannot be de-identified", i+1, len(resources))
		}
		deidResources[i] = deident.Resource{Type: resourceType, Value: value}
	}

	ctx := deident.RunContext{Key: s.deidentKey, RunID: runID}
	_, err := deident.Deidentify(deidResources, *s.deidentRuleset, releasedElements(elements), ctx, nil)
	return err
}

// releasedElements adds to each resource type's declared elements the ones
// trimElements keeps without being asked: the elements FHIR requires for the
// type. De-identification must check exactly what trimming releases.
func releasedElements(declared map[string][]string) map[string][]string {
	if declared == nil {
		return nil
	}
	released := make(map[string][]string, len(declared))
	for resourceType, elements := range declared {
		if len(elements) == 0 {
			continue // trimElements keeps everything, so everything is checked
		}
		withMandatory := append([]string{}, elements...)
		for name := range converter.MandatoryElements(resourceType) {
			withMandatory = append(withMandatory, name)
		}
		released[resourceType] = withMandatory
	}
	return released
}

// splitElements splits an _elements parameter ("code,value[x]") into element
// names; empty gives nil.
func splitElements(raw string) []string {
	var elements []string
	for _, element := range strings.Split(raw, ",") {
		if element = strings.TrimSpace(element); element != "" {
			elements = append(elements, element)
		}
	}
	return elements
}

// writeCompiledQueries writes each rendered query to dir/{resourceType}_{name}.sql
// (one file per named query, so several Observation queries stay separate).
// An empty dir disables writing.
//
// With groupFile set, the file holds the query as it is on its own (PlainSQL)
// under a header saying it was run restricted to that group's patients.
func (s *Server) writeCompiledQueries(dir, resourceType string, rendered []querycompiler.RenderedQuery, groupFile string) {
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		s.log.Warn().Err(err).Str("dir", dir).Msg("Failed to create compiled output directory")
		return
	}
	for _, rq := range rendered {
		name := fmt.Sprintf("%s_%s.sql", resourceType, rq.Name)
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(compiledFileContent(rq, groupFile)), 0644); err != nil {
			s.log.Warn().Err(err).Str("file", path).Msg("Failed to write compiled query")
			continue
		}
		s.log.Debug().Str("file", path).Msg("Compiled query written")
	}
}

// fhirError writes a minimal FHIR OperationOutcome error response.
func fhirError(w http.ResponseWriter, msg string, code int) {
	w.Header().Set("Content-Type", "application/fhir+json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]interface{}{
		"resourceType": "OperationOutcome",
		"issue": []map[string]interface{}{{
			"severity": "error",
			"code":     "processing",
			"details":  map[string]interface{}{"text": msg},
		}},
	})
}

// compiledFileContent is what a compiled-query file contains: the query as it
// is on its own. For a query run inside a group export, a header notes that
// it was executed restricted to the group's patients (the restriction itself
// is only a wrapper, left out here to keep the query readable).
func compiledFileContent(rq querycompiler.RenderedQuery, groupFile string) string {
	if groupFile == "" || rq.PlainSQL == "" {
		return rq.SQL
	}
	return "-- Run for a group export, restricted to the patients selected by " + groupFile + ".\n" +
		"-- Shown below as the query is on its own, without that restriction.\n\n" + rq.PlainSQL
}

// patientSearches expands a search for one patient into one search per number
// of that patient (active and old): Patient by _id, every other type by
// patient. Without such a param, or without old numbers, it returns the
// search itself.
func patientSearches(pm *patientnumbers.Registry, resourceType string, params map[string]string) []map[string]string {
	key := "patient"
	if resourceType == "Patient" {
		key = "_id"
	}
	value, ok := params[key]
	if !ok || pm == nil {
		return []map[string]string{params}
	}
	prefix := ""
	if strings.HasPrefix(value, "Patient/") {
		prefix, value = "Patient/", strings.TrimPrefix(value, "Patient/")
	}
	numbers := pm.WithOldNumbers([]string{value})
	out := make([]map[string]string, len(numbers))
	for i, n := range numbers {
		p := make(map[string]string, len(params))
		for k, v := range params {
			p[k] = v
		}
		p[key] = prefix + n
		out[i] = p
	}
	return out
}
