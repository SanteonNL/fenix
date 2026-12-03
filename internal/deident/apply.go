package deident

import (
	"fmt"
	"strings"
	"time"

	"github.com/SanteonNL/fenix/internal/models/fhir"
)

// Resource pairs a FHIR resourceType with its concrete Go value — a pointer
// to a fhir.* struct (e.g. *fhir.Patient), or a map[string]interface{} for a
// resource type the converter has no typed model for (Deidentify refuses to
// run against these — see below).
type Resource struct {
	Type  string
	Value interface{}
}

// walked is one resource together with its walked fields and the original
// id of the patient it is about, captured before any mutation so that
// hashing Patient.id doesn't corrupt the shift-offset linkID computed from
// it (see resolvePatientAnchor).
type walked struct {
	res           Resource
	fields        []Field
	patientAnchor string // original Patient.id this resource is about; "" if none found
}

// Deidentify de-identifies resources in place against rs.
//
// elements, keyed by resource type, is the caller's declared _elements list
// (e.g. parsed from a request's _elements query param); a missing entry for
// a resource type means "use whatever fields are actually present" (the
// struct-walk fallback). related supplies any RelatedPerson resources in
// scope, used to resolve shared shift offsets for linked patients (LinkID).
//
// Returns the coverage report for every resource considered. If any field is
// uncovered, no resource is mutated and the returned error names every
// uncovered path — a request/batch with an uncovered element must not be
// served or written. A rule that cannot be applied (a value that does not
// parse as a date, a hash on a code, a reference that is not "Type/id") also
// returns an error, naming the path but never the value; resources may then
// be partly de-identified, so the caller must discard all of them.
func Deidentify(resources []Resource, rs Ruleset, elements map[string][]string, ctx RunContext, related []fhir.RelatedPerson) ([]Coverage, error) {
	all := make([]walked, 0, len(resources))
	var allCoverage []Coverage
	uncoveredSet := map[string]bool{}

	for _, res := range resources {
		if _, isMap := res.Value.(map[string]interface{}); isMap {
			return nil, fmt.Errorf("deident: resource type %q has no typed FHIR model; cannot verify de-identification coverage", res.Type)
		}

		fields := Walk(res.Type, res.Value)
		if declared, ok := elements[res.Type]; ok {
			fields = restrictToDeclared(res.Type, fields, declared)
		}

		cov, uncovered := CheckCoverage(rs, fields)
		allCoverage = append(allCoverage, cov...)
		for _, u := range uncovered {
			uncoveredSet[u] = true
		}

		all = append(all, walked{
			res:           res,
			fields:        fields,
			patientAnchor: resolvePatientAnchor(res.Type, fields),
		})
	}

	if len(uncoveredSet) > 0 {
		paths := make([]string, 0, len(uncoveredSet))
		for p := range uncoveredSet {
			paths = append(paths, p)
		}
		return allCoverage, fmt.Errorf("deident: %d element(s) not covered by any rule: %s", len(paths), strings.Join(paths, ", "))
	}

	covByPath := make(map[string]Coverage, len(allCoverage))
	for _, c := range allCoverage {
		covByPath[c.Path] = c
	}

	// Pass 1: hash every resource's own id field (Patient.id is the standard
	// ruleset's only such rule, but any resource type's id can carry one).
	// Must run, and complete, before pass 2 so date-shift linkIDs (captured
	// in patientAnchor above) still reflect the original id.
	for _, w := range all {
		idPath := w.res.Type + ".id"
		cov, ok := covByPath[idPath]
		if !ok {
			continue
		}
		for _, f := range w.fields {
			if f.Path != idPath {
				continue
			}
			for _, rule := range cov.Rules {
				if rule.Action != ActionHash {
					continue
				}
				if old, ok := f.Get(); ok {
					if err := f.Set(ctx.Hash(old)); err != nil {
						return allCoverage, fieldError(f, err)
					}
				}
			}
		}
	}

	// Pass 2: everything else — hash (e.g. identifier), shift, first-of-month,
	// clamp-age, and any reference to a resource type whose id is hashed.
	// none is a no-op (the value is already correct).
	//
	// A reference is hashed by its own id, directly — not by matching it
	// against a sibling resource hashed in pass 1. ctx.Hash is a pure
	// function of (key, runID, value), so hashing "123" here always equals
	// hashing "123" as Patient.id, whether or not that Patient resource is
	// present in this same batch/request (it usually isn't: the CLI
	// de-identifies one SQL file — one resource type — at a time, and the
	// live server one resource type per request). This is also why the
	// caller must keep RunID stable across everything it considers "the
	// same delivery" — see RunContext.
	for _, w := range all {
		idPath := w.res.Type + ".id"
		linkID := linkIDFor(w, related)
		for _, f := range w.fields {
			if f.Path == idPath {
				continue
			}
			cov, ok := covByPath[f.Path]
			if !ok {
				continue
			}
			var err error
			if f.Kind == KindReference {
				err = applyReference(f, cov.Rules, rs, ctx)
			} else {
				err = applyField(f, cov.Rules, ctx, linkID)
			}
			if err != nil {
				return allCoverage, fieldError(f, err)
			}
		}
	}

	return allCoverage, nil
}

// fieldError names the path of the field a rule could not be applied to, and
// never its value: the error reaches logs and HTTP responses.
func fieldError(f Field, err error) error {
	return fmt.Errorf("deident: %s: %w", f.Path, err)
}

// applyReference hashes the id portion of a reference, keeping the resource
// type prefix ("Patient/123" -> "Patient/<hash>"). It does so whenever the
// ruleset hashes the id of the type the reference points at, whatever rule
// covers the reference field itself: there is never a legitimate reason to
// hash a resource's id but leave a reference to it unrewritten, since that
// would leak the original id. A hash rule on the reference field itself
// hashes it too, whatever type it points at. A none rule otherwise releases
// it unchanged; any other action cannot apply to a reference.
func applyReference(f Field, rules []Rule, rs Ruleset, ctx RunContext) error {
	reference, ok := f.Get()
	if !ok {
		return nil
	}
	targetType, targetID := refType(reference), refID(reference)

	mustHash := len(rulesHashingResourceType(rs, targetType)) > 0
	for _, rule := range rules {
		switch rule.Action {
		case ActionHash:
			mustHash = true
		case ActionNone:
		default:
			return fmt.Errorf("action %q cannot apply to a reference", rule.Action)
		}
	}
	if !mustHash {
		return nil
	}
	if targetType == "" || targetID == "" {
		return fmt.Errorf("cannot hash a reference that is not of the form Type/id")
	}
	return f.Set(targetType + "/" + ctx.Hash(targetID))
}

// ruleResourceType extracts the resource type a rule's own id-path names,
// e.g. "Patient" from "Patient.id".
func ruleResourceType(path string) string {
	if i := strings.Index(path, "."); i >= 0 {
		return path[:i]
	}
	return path
}

// applyField applies rules (already in canonical execution order) to f in
// sequence. It fails when a rule cannot be applied, rather than leave the
// original value in place.
func applyField(f Field, rules []Rule, ctx RunContext, linkID string) error {
	for _, rule := range rules {
		var err error
		switch rule.Action {
		case ActionNone:
			// no-op — the value is released unchanged, deliberately.
		case ActionHash:
			err = applyHash(f, ctx)
		case ActionShift:
			offsetDays := ctx.ShiftOffsetDays(linkID, *rule.MaxDays)
			err = applyDateTransform(f, func(t time.Time) time.Time { return ShiftDate(t, offsetDays) }, true)
		case ActionFirstOfMonth:
			err = applyDateTransform(f, FirstOfMonth, false)
		case ActionClampAge:
			err = applyDateTransform(f, func(t time.Time) time.Time {
				return ClampAge(t, *rule.MinAge, *rule.MaxAge, time.Now())
			}, false)
		default:
			err = fmt.Errorf("unknown action %q", rule.Action)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", rule.Action, err)
		}
	}
	return nil
}

func applyHash(f Field, ctx RunContext) error {
	if f.Kind == KindOpaque {
		return f.Set("")
	}
	value, ok := f.Get()
	if !ok {
		return nil
	}
	return f.Set(ctx.Hash(value))
}

// applyDateTransform parses f's current value, applies transform, and
// writes the result back. preserveLayout keeps shift's original granularity
// (a dateTime with a time component stays a dateTime); first-of-month and
// clamp-age always write back a plain date, since both intentionally
// collapse to date-level precision. A value that is not a FHIR date is an
// error: leaving it as it is would release it untransformed.
func applyDateTransform(f Field, transform func(time.Time) time.Time, preserveLayout bool) error {
	if f.Kind == KindOpaque {
		return f.Set("")
	}
	value, ok := f.Get()
	if !ok {
		return nil
	}
	if f.Kind == KindDate {
		parsed, err := time.Parse(dateOnlyLayout, value)
		if err != nil {
			return fmt.Errorf("not a FHIR date")
		}
		return f.Set(transform(parsed).Format(dateOnlyLayout))
	}
	parsed, layout, err := ParseFHIRDateish(value)
	if err != nil {
		return err
	}
	if !preserveLayout {
		layout = dateOnlyLayout
	}
	return f.Set(transform(parsed).Format(layout))
}

// resolvePatientAnchor finds the original id of the patient a resource is
// about: its own id, if it is a Patient; otherwise the id half of its
// subject/patient reference. Must run before any hashing so it captures the
// pre-hash id, matching what a dependent resource's own anchor lookup (via
// its still-original subject reference, since this all runs before pass 1)
// will also resolve to.
func resolvePatientAnchor(resourceType string, fields []Field) string {
	if resourceType == "Patient" {
		for _, f := range fields {
			if f.Path == "Patient.id" {
				if v, ok := f.Get(); ok {
					return v
				}
			}
		}
		return ""
	}
	for _, f := range fields {
		if f.Kind != KindReference {
			continue
		}
		tail := f.Path
		if i := strings.LastIndex(f.Path, "."); i >= 0 {
			tail = f.Path[i+1:]
		}
		if tail != "subject" && tail != "patient" {
			continue
		}
		v, ok := f.Get()
		if !ok || refType(v) != "Patient" {
			continue
		}
		return refID(v)
	}
	return ""
}

// linkIDFor returns the linkID a resource's date fields should shift by: the
// LinkID-resolved anchor of the patient it's about, or — for the rare
// resource with no discoverable patient anchor — its own type as a
// deterministic-but-unlinked fallback (documented limitation: such a
// resource's dates won't necessarily shift in step with its patient's).
func linkIDFor(w walked, related []fhir.RelatedPerson) string {
	if w.patientAnchor == "" {
		return w.res.Type
	}
	return LinkID(w.patientAnchor, related)
}

// restrictToDeclared keeps only fields whose top-level element (the segment
// right after resourceType, e.g. "code" in "Observation.code.coding.system")
// is named in declared — matching FHIR _elements semantics, where selecting
// a composite element includes its whole subtree. A choice element
// "value[x]" keeps every typed variant (valueQuantity, valueString, ...).
// "id" is always kept regardless of declared, since Bulk Data _elements
// never excludes it.
//
// declared must name every element the caller actually releases, including
// the ones it keeps without being asked (such as the elements FHIR requires):
// a field dropped here is neither checked nor transformed, so the caller must
// remove it from the output.
func restrictToDeclared(resourceType string, fields []Field, declared []string) []Field {
	allowed := map[string]bool{"id": true}
	var choices []string
	for _, element := range declared {
		if base, isChoice := strings.CutSuffix(element, "[x]"); isChoice {
			choices = append(choices, base)
		} else {
			allowed[element] = true
		}
	}
	prefix := resourceType + "."
	out := fields[:0]
	for _, f := range fields {
		rest := strings.TrimPrefix(f.Path, prefix)
		top := rest
		if i := strings.Index(rest, "."); i >= 0 {
			top = rest[:i]
		}
		if allowed[top] || isChoiceVariant(top, choices) {
			out = append(out, f)
		}
	}
	return out
}

// isChoiceVariant reports whether element is a typed variant of one of the
// choice elements: valueQuantity or valueString for "value".
func isChoiceVariant(element string, choices []string) bool {
	for _, choice := range choices {
		if rest, ok := strings.CutPrefix(element, choice); ok && rest != "" && rest[0] >= 'A' && rest[0] <= 'Z' {
			return true
		}
	}
	return false
}
