package converter

import (
	"fmt"
	"os"
	"strings"

	"github.com/SanteonNL/fenix/internal/models/fhir"
	"github.com/rs/zerolog"
)

// ProfileService loads FHIR StructureDefinition profiles and provides the
// valueset binding URI for any FHIR path (e.g. "Patient.gender" →
// "http://hl7.org/fhir/ValueSet/administrative-gender").
type ProfileService struct {
	pathToValueset map[string]string // "Patient.gender" → valueset URI (no version)
	pathToStrength map[string]string // "Patient.gender" → binding strength (required, extensible, ...)
	elements       map[string]*ElementRule
	children       map[string][]string // parent element path → paths one segment deeper
	logger         zerolog.Logger
}

// NewProfileService creates an empty service.
func NewProfileService(logger zerolog.Logger) *ProfileService {
	return &ProfileService{
		pathToValueset: make(map[string]string),
		pathToStrength: make(map[string]string),
		elements:       make(map[string]*ElementRule),
		children:       make(map[string][]string),
		logger:         logger,
	}
}

// LoadProfile parses a single StructureDefinition JSON file and registers all
// code-type element bindings found in the snapshot.
func (p *ProfileService) LoadProfile(filePath string) error {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("read %s: %w", filePath, err)
	}

	sd, err := fhir.UnmarshalStructureDefinition(data)
	if err != nil {
		return fmt.Errorf("unmarshal %s: %w", filePath, err)
	}
	if sd.Snapshot == nil {
		return nil
	}

	count := 0
	for _, element := range sd.Snapshot.Element {
		p.registerElement(sd.Url, element)
		if element.Binding == nil || element.Binding.ValueSet == nil {
			continue
		}
		for _, t := range element.Type {
			if t.Code == "code" || t.Code == "Coding" || t.Code == "CodeableConcept" {
				path := element.Path
				vs := stripVersion(*element.Binding.ValueSet)
				p.pathToValueset[path] = vs
				p.pathToStrength[path] = element.Binding.Strength.Code()
				count++
				break
			}
		}
	}

	p.logger.Info().
		Str("file", filePath).
		Int("bindings", count).
		Msg("Loaded FHIR profile")
	return nil
}

// LoadDir loads all .json StructureDefinition files from a directory.
func (p *ProfileService) LoadDir(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("read dir %s: %w", dir, err)
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".json") {
			continue
		}
		if err := p.LoadProfile(dir + "/" + e.Name()); err != nil {
			p.logger.Warn().Err(err).Str("file", e.Name()).Msg("Skipping profile")
		}
	}
	return nil
}

// ValuesetURI returns the binding valueset URI for a given FHIR path,
// e.g. ValuesetURI("Patient.gender") → "http://hl7.org/fhir/ValueSet/administrative-gender".
// Returns "" if no binding is registered for the path.
func (p *ProfileService) ValuesetURI(fhirPath string) string {
	return p.pathToValueset[fhirPath]
}

// StrictBinding reports whether the binding at fhirPath is required or
// extensible: the codes are expected to come from the valueset, so a code
// outside it is worth a warning even when no concept map targets the valueset.
func (p *ProfileService) StrictBinding(fhirPath string) bool {
	s := p.pathToStrength[fhirPath]
	return s == "required" || s == "extensible"
}

// applyConceptMappings recursively walks a raw FHIR resource map.
// currentPath is the FHIR path of the current map level (e.g. "Encounter" at root,
// "Encounter.statusHistory" when recursing into statusHistory items).
//
// A profile binding can sit on three different shapes of element:
//   - a plain `code` field (e.g. Patient.gender) — the field's own string
//     value is the code to translate.
//   - a `Coding` (e.g. a valueCoding) — the code lives in that object's own
//     "code" field.
//   - a `CodeableConcept` (e.g. Observation.code) — the codes live one level
//     deeper, in its "coding" array's "code" fields. Every coding under one
//     CodeableConcept is translated against the same binding, since FHIR
//     doesn't let a profile bind per-coding-system within one element.
//
// Either way, concepts.Translate is only told the bare code — it has no
// notion of which coding system a given code belongs to (see
// ConceptMapService.Translate), so entries from different source systems
// that happen to share a literal code value cannot be disambiguated.
//
// unmapped, when not nil, is told about every source code that went through a
// concept map: the code, what it became, how it was treated (MapValid: already a
// target code, MapMapped: an explicit mapping, MapDefault: replaced by the
// fallback, MapNone: left as it is) and the path of the element holding the code.
// For a required or extensible binding it is also told about a code outside the
// valueset when no concept map targets it (MapNoMap). Callers that only care
// about the codes without a mapping check codeNote.unmapped.
func applyConceptMappings(raw map[string]any, currentPath string, profile *ProfileService, concepts *ConceptMapService, unmapped func(codeNote)) {
	if profile == nil || concepts == nil {
		return
	}

	for field, val := range raw {
		childPath := currentPath + "." + field
		vsURI := profile.ValuesetURI(childPath)
		note := unmapped
		if unmapped != nil && vsURI != "" && !profile.StrictBinding(childPath) {
			// a preferred or example binding: other codes are fine without a concept map
			note = func(u codeNote) {
				if u.status != MapNoMap {
					unmapped(u)
				}
			}
		}

		switch v := val.(type) {
		case string:
			if vsURI != "" {
				mapped, _, _, status := concepts.TranslateStatus(vsURI, v)
				if status == MapMapped || status == MapDefault {
					raw[field] = mapped
				}
				noteCode(note, childPath, v, mapped, status)
			}
		case []byte:
			if vsURI != "" {
				mapped, _, _, status := concepts.TranslateStatus(vsURI, string(v))
				if status == MapMapped || status == MapDefault {
					raw[field] = mapped
				}
				noteCode(note, childPath, string(v), mapped, status)
			}
		case map[string]any:
			if vsURI != "" {
				translateCodingLike(v, vsURI, concepts, childPath, note)
			}
			applyConceptMappings(v, childPath, profile, concepts, unmapped)
		case []any:
			for _, elem := range v {
				if m, ok := elem.(map[string]any); ok {
					if vsURI != "" {
						translateCodingLike(m, vsURI, concepts, childPath, note)
					}
					applyConceptMappings(m, childPath, profile, concepts, unmapped)
				}
			}
		}
	}
}

// translateCodingLike translates the code(s) inside a Coding or
// CodeableConcept JSON object bound to vsURI. A CodeableConcept carries its
// codes in a "coding" array; a bare Coding carries "code" directly on v.
//
// "coding" can still be a single bare object rather than a one-element
// array at this point: applyConceptMappings runs before
// validateThroughStruct's normalizeNestedArrays, which is what wraps a
// single row's coding into an array to match the FHIR struct's []Coding
// field — so both shapes have to be handled here.
func translateCodingLike(v map[string]any, vsURI string, concepts *ConceptMapService, path string, unmapped func(codeNote)) {
	if codingsRaw, ok := v["coding"]; ok {
		switch codings := codingsRaw.(type) {
		case []any:
			for _, c := range codings {
				if coding, ok := c.(map[string]any); ok {
					translateCode(coding, vsURI, concepts, path+".coding.code", unmapped)
				}
			}
		case map[string]any:
			translateCode(codings, vsURI, concepts, path+".coding.code", unmapped)
		}
		return
	}
	translateCode(v, vsURI, concepts, path+".code", unmapped)
}

// translateCode translates m["code"] in place, and syncs m["display"] and
// m["system"] to the mapping's target display/system — but only when the
// mapping actually supplied one, so a mapping that left display_target or
// its group's target system unset doesn't blank out what was already there.
// Leaving system stale would otherwise be actively wrong: a translated code
// from a different code system (e.g. a LOINC code) left under the source's
// original system URI misrepresents what the code actually is.
func translateCode(m map[string]any, vsURI string, concepts *ConceptMapService, path string, unmapped func(codeNote)) {
	code, ok := m["code"].(string)
	if !ok {
		return
	}
	mapped, display, system, status := concepts.TranslateStatus(vsURI, code)
	noteCode(unmapped, path, code, mapped, status)
	if status != MapMapped && status != MapDefault {
		return
	}
	m["code"] = mapped
	if display != "" {
		m["display"] = display
	}
	if system != "" {
		m["system"] = system
	}
}

func rawToString(val any) string {
	switch v := val.(type) {
	case string:
		return v
	case []byte:
		return string(v)
	}
	return ""
}

// codeNote is a source code at an element bound to a valueset, and what the
// concept map of that valueset made of it.
type codeNote struct {
	path   string // element holding the code, e.g. "Patient.gender" or "Observation.code.coding.code"
	code   string // the source code
	target string // what it became: the mapped code (MapMapped), the map's fallback (MapDefault), or the code itself
	status string // MapValid, MapMapped, MapDefault, MapNone or MapNoMap
}

// unmapped reports whether the code has no explicit mapping (and is not a valid target code either).
func (n codeNote) unmapped() bool {
	return n.status == MapDefault || n.status == MapNone || n.status == MapNoMap
}

// viaMap reports whether a concept map handled the code: it targets the code's valueset.
func (n codeNote) viaMap() bool {
	return n.status == MapValid || n.status == MapMapped || n.status == MapDefault || n.status == MapNone
}

// noteCode tells note about a code that went through a concept map, or that
// has none although its binding asks for one (MapNoMap). A code at an element
// without a concept map that is fine as it is (status "") is not reported.
func noteCode(note func(codeNote), path, code, target, status string) {
	if note == nil || status == "" {
		return
	}
	note(codeNote{path: path, code: code, target: target, status: status})
}
