package fhirserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/SanteonNL/fenix/internal/conformance"
	"github.com/google/uuid"
)

// SetConformance makes the server serve the conformance resources of store
// (search by url, read, ValueSet/$expand, ValueSet/$validate-code) and use its
// ValueSets for the :in / :not-in search modifiers. Call before serving.
func (s *Server) SetConformance(store *conformance.Store) { s.conformance = store }

// valueSetMembers is the expander for :in / :not-in, or nil without a store.
func (s *Server) valueSetMembers() valueSetMembersFunc {
	if s.conformance == nil {
		return nil
	}
	return s.conformance.Members
}

// filterDeps are the expander for :in / :not-in and the resolver for chained params.
func (s *Server) filterDeps() filterDeps {
	return filterDeps{expand: s.valueSetMembers(), chain: s.chainIDs}
}

// chainIDs resolves a chained param: the ids of the targetType resources that
// match targetParam=value, found with an ordinary search on targetType.
func (s *Server) chainIDs(targetType, targetParam, value string) (map[string]bool, error) {
	resources, found, err := s.searchContext(context.Background(), targetType, map[string]string{targetParam: value})
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("no queries configured for resource type %q in source %q", targetType, s.source)
	}
	ids := make(map[string]bool, len(resources))
	for _, r := range resources {
		b, err := json.Marshal(r)
		if err != nil {
			continue
		}
		var head struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(b, &head) == nil && head.ID != "" {
			ids[head.ID] = true
		}
	}
	return ids, nil
}

// checkSearchParams refuses a search FENIX cannot evaluate correctly, instead
// of silently filtering everything (or nothing) away: an :in / :not-in
// ValueSet that cannot be expanded, a chained param whose target type has
// no queries, or a modifier that is neither pushed down nor evaluated in Go.
func (s *Server) checkSearchParams(resourceType string, fhirParams map[string]string) error {
	if parameter, unsupported := unsupportedModifierParam(resourceType, fhirParams, s.compiler.PushdownCodes(s.source, resourceType), s.compiler.SearchParamField); unsupported {
		return unsupportedSearchParamError{parameter: parameter}
	}
	if err := s.checkValueSetParams(fhirParams); err != nil {
		return err
	}
	for code := range fhirParams {
		if _, target, targetParam, ok := chainedParam(code); ok {
			rendered, err := s.render(target, map[string]string{targetParam: fhirParams[code]}, "")
			if err != nil {
				return fmt.Errorf("%s: %w", code, err)
			}
			if len(rendered) == 0 {
				return fmt.Errorf("%s: resource type %q is not configured for source %q", code, target, s.source)
			}
		}
	}
	return nil
}

// checkValueSetParams refuses a search whose :in / :not-in ValueSets cannot be
// expanded.
func (s *Server) checkValueSetParams(fhirParams map[string]string) error {
	for code, urls := range valueSetParams(fhirParams) {
		if s.conformance == nil {
			return fmt.Errorf("%s: no ValueSets are loaded (configure inputs.valueSets, inputs.packages or inputs.terminologyServers)", code)
		}
		for _, u := range urls {
			if _, err := s.conformance.Members(unescape(u)); err != nil {
				return fmt.Errorf("%s: %w", code, err)
			}
		}
	}
	return nil
}

// handleConformance serves /r4/<type>[/<id>][/$operation] for the conformance resource types.
func (s *Server) handleConformance(w http.ResponseWriter, r *http.Request, resourceType string, rest []string) {
	if s.conformance == nil {
		fhirError(w, fmt.Sprintf("no %s resources are loaded (configure inputs.packages or the terminology folders)", resourceType), http.StatusNotFound)
		return
	}
	if r.Method != http.MethodGet && !(r.Method == http.MethodPost && len(rest) > 0 && strings.HasPrefix(rest[len(rest)-1], "$")) {
		fhirError(w, "method not allowed; conformance resources are read-only", http.StatusMethodNotAllowed)
		return
	}
	params, err := operationParams(r)
	if err != nil {
		fhirError(w, err.Error(), http.StatusBadRequest)
		return
	}

	switch {
	case len(rest) == 0 || (len(rest) == 1 && rest[0] == ""):
		s.conformanceSearch(w, r, resourceType, params)
	case len(rest) == 1 && strings.HasPrefix(rest[0], "$"):
		s.conformanceOperation(w, resourceType, rest[0], "", params)
	case len(rest) == 1:
		e, ok := s.conformance.Read(resourceType, rest[0])
		if !ok {
			fhirError(w, fmt.Sprintf("%s/%s not found", resourceType, rest[0]), http.StatusNotFound)
			return
		}
		raw, err := e.Content()
		if err != nil {
			fhirError(w, fmt.Sprintf("%s/%s: %v", resourceType, rest[0], err), http.StatusInternalServerError)
			return
		}
		writeFHIR(w, http.StatusOK, raw)
	case len(rest) == 2 && strings.HasPrefix(rest[1], "$"):
		s.conformanceOperation(w, resourceType, rest[1], rest[0], params)
	default:
		fhirError(w, "not found", http.StatusNotFound)
	}
}

func (s *Server) conformanceSearch(w http.ResponseWriter, r *http.Request, resourceType string, params map[string]string) {
	count, offset, err := parsePaging(params)
	if err != nil {
		fhirError(w, err.Error(), http.StatusBadRequest)
		return
	}
	delete(params, "_count")
	delete(params, "_offset")
	delete(params, "_format")
	found, err := s.conformance.Search(resourceType, params)
	if err != nil {
		fhirError(w, err.Error(), http.StatusBadRequest)
		return
	}
	total := len(found)
	if count > 0 {
		if offset > len(found) {
			offset = len(found)
		}
		end := offset + count
		if end > len(found) {
			end = len(found)
		}
		found = found[offset:end]
	}
	entries := make([]map[string]any, 0, len(found))
	for _, e := range found {
		raw, err := e.Content()
		if err != nil {
			s.log.Warn().Err(err).Str("file", e.Origin).Msg("Skipping unreadable conformance resource")
			continue
		}
		entries = append(entries, map[string]any{"fullUrl": resourceType + "/" + e.ID, "resource": raw})
	}
	bundle := map[string]any{"resourceType": "Bundle", "type": "searchset", "total": total, "entry": entries}
	if count > 0 {
		bundle["link"] = pagingLinks(r.URL, offset, count, total)
	}
	writeFHIRJSON(w, http.StatusOK, bundle)
}

func (s *Server) conformanceOperation(w http.ResponseWriter, resourceType, op, id string, params map[string]string) {
	if resourceType == "CodeSystem" {
		s.codeSystemOperation(w, op, id, params)
		return
	}
	if resourceType != "ValueSet" {
		fhirError(w, fmt.Sprintf("operation %s is not supported on %s", op, resourceType), http.StatusNotFound)
		return
	}
	ref := params["url"]
	if v := params["valueSetVersion"]; v != "" && ref != "" {
		ref += "|" + v
	}
	if id != "" {
		ref = "ValueSet/" + id
	}
	if ref == "" {
		fhirError(w, op+" needs a url parameter or a ValueSet id in the path", http.StatusBadRequest)
		return
	}
	switch op {
	case "$expand":
		s.valueSetExpand(w, ref, params)
	case "$validate-code":
		s.valueSetValidateCode(w, ref, params)
	default:
		fhirError(w, fmt.Sprintf("operation %s is not supported (supported: $expand, $validate-code)", op), http.StatusNotFound)
	}
}

func (s *Server) valueSetExpand(w http.ResponseWriter, ref string, params map[string]string) {
	x, err := s.conformance.Expand(ref)
	if err != nil {
		status := http.StatusUnprocessableEntity
		if strings.Contains(err.Error(), "is not loaded") {
			status = http.StatusNotFound
		}
		fhirError(w, err.Error(), status)
		return
	}
	concepts := x.Concepts
	if f := strings.ToLower(params["filter"]); f != "" {
		var keep []conformance.Concept
		for _, c := range concepts {
			if strings.Contains(strings.ToLower(c.Display), f) || strings.Contains(strings.ToLower(c.Code), f) {
				keep = append(keep, c)
			}
		}
		concepts = keep
	}
	total := len(concepts)
	offset, _ := strconv.Atoi(params["offset"])
	if offset < 0 || offset > total {
		offset = total
	}
	page := concepts[offset:]
	if n, err := strconv.Atoi(params["count"]); err == nil && n >= 0 && n < len(page) {
		page = page[:n]
	}

	vs := map[string]any{}
	if x.Entry != nil {
		if raw, err := x.Entry.Content(); err == nil {
			_ = json.Unmarshal(raw, &vs)
		}
	} else {
		vs["resourceType"], vs["url"], vs["status"] = "ValueSet", x.URL, "active"
		if x.Version != "" {
			vs["version"] = x.Version
		}
	}
	contains := make([]conformance.Concept, len(page))
	copy(contains, page)
	vs["expansion"] = map[string]any{
		"identifier": "urn:uuid:" + uuid.NewString(),
		"timestamp":  time.Now().UTC().Format(time.RFC3339),
		"total":      total,
		"offset":     offset,
		"parameter":  []map[string]any{{"name": "expansion-source", "valueString": x.Source}},
		"contains":   contains,
	}
	writeFHIRJSON(w, http.StatusOK, vs)
}

func (s *Server) valueSetValidateCode(w http.ResponseWriter, ref string, params map[string]string) {
	code, system := params["code"], params["system"]
	if code == "" {
		fhirError(w, "$validate-code needs a code parameter", http.StatusBadRequest)
		return
	}
	found, display, err := s.conformance.ValidateCode(ref, system, code)
	if err != nil {
		fhirError(w, err.Error(), http.StatusUnprocessableEntity)
		return
	}
	out := []map[string]any{{"name": "result", "valueBoolean": found}}
	if found && display != "" {
		out = append(out, map[string]any{"name": "display", "valueString": display})
		if want := params["display"]; want != "" && !strings.EqualFold(want, display) {
			out = append(out, map[string]any{"name": "message", "valueString": fmt.Sprintf("display %q does not match %q", want, display)})
		}
	}
	if !found {
		out = append(out, map[string]any{"name": "message", "valueString": fmt.Sprintf("%s|%s is not in ValueSet %s", system, code, ref)})
	}
	writeFHIRJSON(w, http.StatusOK, map[string]any{"resourceType": "Parameters", "parameter": out})
}

// codeSystemOperation serves CodeSystem/$lookup and CodeSystem/$validate-code
// against the loaded CodeSystems (packages, folders and the CodeSystems built
// from sources, e.g. the NZa tables). The code system is named by system (for
// $lookup) or url (for $validate-code), either with version, or by the id in
// the path; a coding parameter (POST) sets system and code.
func (s *Server) codeSystemOperation(w http.ResponseWriter, op, id string, params map[string]string) {
	if op != "$lookup" && op != "$validate-code" {
		fhirError(w, fmt.Sprintf("operation %s is not supported on CodeSystem (supported: $lookup, $validate-code)", op), http.StatusNotFound)
		return
	}
	ref := params["system"]
	if ref == "" {
		ref = params["url"]
	}
	if v := params["version"]; v != "" && ref != "" {
		ref += "|" + v
	}
	if id != "" {
		ref = "CodeSystem/" + id
	}
	code := params["code"]
	if ref == "" || code == "" {
		fhirError(w, op+" needs a code and a system (or url, or a CodeSystem id in the path)", http.StatusBadRequest)
		return
	}
	info, found, err := s.conformance.LookupCode(ref, code)
	if err != nil {
		status := http.StatusUnprocessableEntity
		var nl conformance.ErrCodeSystemNotLoaded
		if errors.As(err, &nl) {
			status = http.StatusNotFound
		}
		fhirError(w, err.Error(), status)
		return
	}
	if op == "$lookup" {
		if !found {
			msg := fmt.Sprintf("code %q is not in CodeSystem %s", code, ref)
			if info.Content != "complete" {
				msg += fmt.Sprintf(" (only a %s of it is loaded)", info.Content)
			}
			fhirError(w, msg, http.StatusNotFound)
			return
		}
		writeFHIRJSON(w, http.StatusOK, map[string]any{"resourceType": "Parameters", "parameter": lookupParameters(info)})
		return
	}
	writeFHIRJSON(w, http.StatusOK, map[string]any{"resourceType": "Parameters",
		"parameter": validateCodeParameters(info, found, ref, params["display"])})
}

// lookupParameters is the $lookup answer: name, version, display, designation and property.
func lookupParameters(c *conformance.CodeInfo) []map[string]any {
	out := []map[string]any{}
	if c.Name != "" {
		out = append(out, map[string]any{"name": "name", "valueString": c.Name})
	}
	if c.Version != "" {
		out = append(out, map[string]any{"name": "version", "valueString": c.Version})
	}
	if c.Display != "" {
		out = append(out, map[string]any{"name": "display", "valueString": c.Display})
	}
	if c.Definition != "" {
		out = append(out, map[string]any{"name": "definition", "valueString": c.Definition})
	}
	for _, d := range c.Designations {
		part := []map[string]any{}
		if d.Language != "" {
			part = append(part, map[string]any{"name": "language", "valueCode": d.Language})
		}
		if len(d.Use) > 0 {
			part = append(part, map[string]any{"name": "use", "valueCoding": d.Use})
		}
		part = append(part, map[string]any{"name": "value", "valueString": d.Value})
		out = append(out, map[string]any{"name": "designation", "part": part})
	}
	for _, p := range c.Properties {
		out = append(out, map[string]any{"name": "property", "part": []map[string]any{
			{"name": "code", "valueCode": p.Code},
			{"name": "value", p.ValueType: p.Value},
		}})
	}
	return out
}

// validateCodeParameters is the CodeSystem/$validate-code answer. A retired code is valid
// (it exists) with a message; a display that is neither the display nor a designation is
// result false, as terminology servers do.
func validateCodeParameters(c *conformance.CodeInfo, found bool, ref, display string) []map[string]any {
	if !found {
		msg := fmt.Sprintf("code %q is not in CodeSystem %s", c.Code, ref)
		if c.Content != "complete" {
			msg += fmt.Sprintf(" (only a %s of it is loaded, so the code may still exist)", c.Content)
		}
		return []map[string]any{{"name": "result", "valueBoolean": false}, {"name": "message", "valueString": msg}}
	}
	result, msgs := true, []string{}
	if display != "" && display != c.Display {
		known := false
		for _, d := range c.Designations {
			if d.Value == display {
				known = true
			}
		}
		switch {
		case known:
			msgs = append(msgs, fmt.Sprintf("display %q is a designation, not the display %q", display, c.Display))
		case strings.EqualFold(display, c.Display):
			msgs = append(msgs, fmt.Sprintf("display %q differs only in case from %q", display, c.Display))
		default:
			result = false
			msgs = append(msgs, fmt.Sprintf("display %q does not match %q", display, c.Display))
		}
	}
	if c.Retired() {
		m := "code is retired"
		if end := c.Property("retirementDate"); end != "" {
			m += " since " + end
		}
		msgs = append(msgs, m)
	}
	out := []map[string]any{{"name": "result", "valueBoolean": result}}
	if c.Display != "" {
		out = append(out, map[string]any{"name": "display", "valueString": c.Display})
	}
	if len(msgs) > 0 {
		out = append(out, map[string]any{"name": "message", "valueString": strings.Join(msgs, "; ")})
	}
	return out
}

// operationParams collects the parameters of a request: the query string, and
// for a POST a Parameters resource (valueUri / valueString / valueCode /
// valueCoding) or a form body.
func operationParams(r *http.Request) (map[string]string, error) {
	params := map[string]string{}
	for k, v := range r.URL.Query() {
		if len(v) > 0 {
			params[k] = v[0]
		}
	}
	if r.Method != http.MethodPost {
		return params, nil
	}
	if strings.Contains(r.Header.Get("Content-Type"), "json") {
		var p struct {
			ResourceType string `json:"resourceType"`
			Parameter    []struct {
				Name        string `json:"name"`
				ValueURI    string `json:"valueUri"`
				ValueString string `json:"valueString"`
				ValueCode   string `json:"valueCode"`
				ValueCanon  string `json:"valueCanonical"`
				ValueCoding *struct {
					System, Code, Display string
				} `json:"valueCoding"`
			} `json:"parameter"`
		}
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil || p.ResourceType != "Parameters" {
			return nil, fmt.Errorf("POST body must be a FHIR Parameters resource")
		}
		for _, q := range p.Parameter {
			switch {
			case q.ValueCoding != nil:
				params["system"], params["code"] = q.ValueCoding.System, q.ValueCoding.Code
				if q.ValueCoding.Display != "" {
					params["display"] = q.ValueCoding.Display
				}
			default:
				params[q.Name] = q.ValueURI + q.ValueString + q.ValueCode + q.ValueCanon
			}
		}
		return params, nil
	}
	if err := r.ParseForm(); err != nil {
		return nil, err
	}
	for k, v := range r.PostForm {
		if len(v) > 0 {
			params[k] = v[0]
		}
	}
	return params, nil
}

func writeFHIR(w http.ResponseWriter, status int, raw []byte) {
	w.Header().Set("Content-Type", "application/fhir+json")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

func writeFHIRJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/fhir+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
