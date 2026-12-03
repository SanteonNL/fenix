package findings

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"sync"
	"time"
)

const (
	maxExamples = 3
	maxValues   = 50 // distinct offending values kept per finding
)

// ValueCount is one offending value and how many resources carried it.
type ValueCount struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

// Sample is the full resource of one example, as the converter built it (after
// concept mapping, with the offending values still in place).
type Sample struct {
	ID       string          `json:"id"`
	Resource json.RawMessage `json:"resource"`
}

// Record is one line of the findings file. Kind "finding" is an aggregated
// rule violation; kind "summary" says how many resources of a type were seen,
// which is the denominator a dashboard needs to turn counts into rates.
type Record struct {
	Kind     string    `json:"kind"`
	RunID    string    `json:"run_id"`
	Time     time.Time `json:"time"`
	Source   string    `json:"source,omitempty"`
	Query    string    `json:"query,omitempty"`   // what produced the resources: the SQL file, or the group of an $export; runs with the same source and query are comparable
	Dataset  string    `json:"dataset,omitempty"` // the name the findings dashboard shows the run under: the name of the exported Group
	Resource string    `json:"resource_type,omitempty"`
	Profile  string    `json:"profile,omitempty"` // StructureDefinition the rule came from

	// kind = finding
	Severity    Severity     `json:"severity"`
	Code        string       `json:"code,omitempty"`
	Path        string       `json:"path,omitempty"`
	Message     string       `json:"message,omitempty"`
	Count       int          `json:"count,omitempty"`        // resources affected
	Examples    []string     `json:"examples,omitempty"`     // ids of a few affected resources (summary: of a few clean ones)
	Samples     []Sample     `json:"samples,omitempty"`      // their full resources, only when the collector has IncludeResources set
	Values      []ValueCount `json:"values,omitempty"`       // offending values, most frequent first (capped, see maxValues)
	OtherValues int          `json:"other_values,omitempty"` // resources whose value did not fit under the cap

	// kind = profile: what the source delivered for one element (Path), counted while
	// the converter reads its rows, so before any concept map has changed a value.
	// Values holds the values with their counts when the element is a code-like field.
	Rows     int    `json:"rows,omitempty"`     // rows of the element's fhir_path (resources, for a root element)
	Empty    int    `json:"empty,omitempty"`    // of those, rows where the element is NULL or empty
	Distinct int    `json:"distinct,omitempty"` // distinct non-empty values
	Min      string `json:"min,omitempty"`      // numbers that are not listed value by value
	Max      string `json:"max,omitempty"`
	Note     string `json:"note,omitempty"` // why the values are not listed

	// kind = mapping: what the concept maps did with the codes of one element (Path) in
	// this run, counted as they were applied. Count is all occurrences, OtherValues the
	// occurrences beyond the cap of distinct codes kept.
	Mapped []MappedCode `json:"mapped,omitempty"`

	// kind = summary. Examples and Samples then hold a few clean resources (no
	// finding at all), to compare with the ones a finding shows.
	Seen    int  `json:"seen,omitempty"`    // resources of this type that were built
	Skipped int  `json:"skipped,omitempty"` // of those, resources dropped because they failed validation
	Clean   *int `json:"clean,omitempty"`   // of those, resources without any finding (absent in files written before it was counted)
}

type valueTally struct {
	by    map[string]int
	other int
}

type key struct {
	code, resource, profile, path, message string
}

type typeStats struct {
	seen, skipped, clean int
	examples             []string        // ids of a few clean resources
	samples              []Sample        // their contents, when IncludeResources is set
	cleanIDs             map[string]bool // ids counted in clean, so NotClean can take one back
}

func (c *Collector) statsOf(resourceType string) *typeStats {
	s := c.stats[resourceType]
	if s == nil {
		s = &typeStats{}
		c.stats[resourceType] = s
	}
	return s
}

// Collector aggregates findings. It is safe for concurrent use: the
// converter's build workers all report into the same one.
type Collector struct {
	// IncludeResources keeps the full resource of each example in the findings.
	// Those are real data: leave it off unless the findings file is as protected
	// as the data itself. Set it before the collector is shared.
	IncludeResources bool

	// CountsOnly keeps the findings free of data: no resource ids as examples, no
	// offending values, no resources, no profiled or mapped values. Only rules,
	// paths and counts remain. It wins over IncludeResources and is meant for runs
	// with de-identification on. Set it before the collector is shared.
	CountsOnly bool

	// Profile counts the values of every element while the converter reads its rows
	// (see ProfileTally). ProfileMaxDistinct and ProfileSkip decide which elements
	// are listed value by value. Set before the collector is shared.
	Profile            bool
	ProfileMaxDistinct int
	ProfileSkip        []string

	mu    sync.Mutex
	by    map[key]*Record
	vals  map[key]*valueTally
	stats map[string]*typeStats
	prof  *ProfileTally
	maps  map[string]*mappingTally // per element: codes that went through a concept map
}

func NewCollector() *Collector {
	return &Collector{by: map[key]*Record{}, vals: map[key]*valueTally{}, stats: map[string]*typeStats{}}
}

// Add records that one resource violated a rule. example is the resource id;
// value is the offending value ("man" for an invalid gender code), "" when the
// rule has none (a missing element). A rule that fires several times within
// one resource should be added once per resource, so Count means "resources
// affected" and the value counts add up to it.
func (c *Collector) Add(sev Severity, code, resourceType, profile, path, message, example, value string) {
	c.AddSample(sev, code, resourceType, profile, path, message, example, value, nil)
}

// AddValues records a finding that lists values rather than counting
// resources: codes a dataset asks for that no resource carries. Every value is
// kept (no cap) and counts once; Count is the number of values.
func (c *Collector) AddValues(sev Severity, code, resourceType, path, message string, values []string) {
	if len(values) == 0 {
		return
	}
	k := key{code, resourceType, "", path, message}
	c.mu.Lock()
	defer c.mu.Unlock()
	r, ok := c.by[k]
	if !ok {
		r = &Record{Kind: "finding", Severity: sev, Code: code, Resource: resourceType, Path: path, Message: message}
		c.by[k] = r
	}
	t := c.vals[k]
	if t == nil {
		t = &valueTally{by: map[string]int{}}
		c.vals[k] = t
	}
	for _, v := range values {
		if _, known := t.by[v]; !known && v != "" {
			t.by[v] = 1
			r.Count++
		}
	}
}

// NeedsSample reports whether a finding would still keep the resource of one
// more example, so a caller can skip serialising a resource nobody will keep.
func (c *Collector) NeedsSample(code, resourceType, profile, path, message string) bool {
	if !c.keepsResources() {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	r := c.by[key{code, resourceType, profile, path, message}]
	return r == nil || len(r.Samples) < maxExamples
}

// AddSample is Add plus the example's full resource (JSON), kept when the
// collector has IncludeResources set and the finding has room for it.
func (c *Collector) AddSample(sev Severity, code, resourceType, profile, path, message, example, value string, resource []byte) {
	k := key{code, resourceType, profile, path, message}
	c.mu.Lock()
	defer c.mu.Unlock()
	r, ok := c.by[k]
	if !ok {
		r = &Record{Kind: "finding", Severity: sev, Code: code, Resource: resourceType, Profile: profile, Path: path, Message: message}
		c.by[k] = r
	}
	r.Count++
	if c.CountsOnly {
		return
	}
	if example != "" && len(r.Examples) < maxExamples {
		r.Examples = append(r.Examples, example)
		if c.keepsResources() && resource != nil {
			r.Samples = append(r.Samples, Sample{ID: example, Resource: json.RawMessage(resource)})
		}
	}
	if value == "" {
		return
	}
	t := c.vals[k]
	if t == nil {
		t = &valueTally{by: map[string]int{}}
		c.vals[k] = t
	}
	if _, known := t.by[value]; known || len(t.by) < maxValues {
		t.by[value]++
	} else {
		t.other++
	}
}

// ResourceDone counts one built resource of resourceType; skipped says it was
// dropped because validation failed.
func (c *Collector) ResourceDone(resourceType string, skipped bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.statsOf(resourceType)
	s.seen++
	if skipped {
		s.skipped++
	}
}

// Clean counts one resource of resourceType that has no finding at all, and
// keeps it as an example of good data while there is room, so the dashboard
// can show what a correct resource looks like next to the wrong ones. resource
// serialises it and is only called when its contents will be kept.
func (c *Collector) Clean(resourceType, id string, resource func() []byte) {
	var b []byte
	if c.keepsResources() && resource != nil && id != "" {
		c.mu.Lock()
		want := len(c.statsOf(resourceType).examples) < maxExamples
		c.mu.Unlock()
		if want {
			b = resource() // outside the lock: serialising is the slow part
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.statsOf(resourceType)
	s.clean++
	if id == "" {
		return
	}
	if s.cleanIDs == nil {
		s.cleanIDs = map[string]bool{}
	}
	s.cleanIDs[id] = true
	if c.CountsOnly || len(s.examples) >= maxExamples || slices.Contains(s.examples, id) {
		return
	}
	s.examples = append(s.examples, id)
	if b != nil {
		s.samples = append(s.samples, Sample{ID: id, Resource: json.RawMessage(b)})
	}
}

// NotClean takes back a resource that Clean counted, because a check after
// conversion (the data requirements of a dataset export) found a problem
// with it: it no longer counts as clean nor serves as an example of good data.
// A resource Clean did not count is left alone, so calling it for every
// finding of a resource is fine.
func (c *Collector) NotClean(resourceType, id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.stats[resourceType]
	if s == nil || !s.cleanIDs[id] {
		return
	}
	delete(s.cleanIDs, id)
	s.clean--
	for i, ex := range s.examples {
		if ex == id {
			s.examples = append(s.examples[:i:i], s.examples[i+1:]...)
			break
		}
	}
	for i, sm := range s.samples {
		if sm.ID == id {
			s.samples = append(s.samples[:i:i], s.samples[i+1:]...)
			break
		}
	}
}

// keepsResources reports whether the full resources of examples are kept.
func (c *Collector) keepsResources() bool {
	return c.IncludeResources && !c.CountsOnly
}

// withoutData clears the values a profile or mapping record carries, for a
// collector with CountsOnly set.
func withoutData(record Record) Record {
	if len(record.Values) > 0 || record.Min != "" || record.Max != "" || len(record.Mapped) > 0 {
		record.Note = "values withheld: de-identification is on"
	}
	record.Values, record.Min, record.Max, record.Mapped = nil, "", "", nil
	return record
}

// Empty reports whether nothing was collected.
func (c *Collector) Empty() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.by) == 0 && len(c.stats) == 0 && c.prof == nil && len(c.maps) == 0
}

// Drain returns everything collected so far as records stamped with the run
// and source, and clears the collector. Findings come most severe first, then
// the per-type summaries.
func (c *Collector) Drain(runID, source, query string, now time.Time) []Record {
	c.mu.Lock()
	by, vals, stats, prof, maps := c.by, c.vals, c.stats, c.prof, c.maps
	c.by, c.vals, c.stats, c.prof, c.maps = map[key]*Record{}, map[key]*valueTally{}, map[string]*typeStats{}, nil, nil
	c.mu.Unlock()

	out := make([]Record, 0, len(by)+len(stats))
	for k, r := range by {
		r.RunID, r.Time, r.Source, r.Query = runID, now, source, query
		if t := vals[k]; t != nil {
			for v, n := range t.by {
				r.Values = append(r.Values, ValueCount{v, n})
			}
			sort.Slice(r.Values, func(i, j int) bool {
				if r.Values[i].Count != r.Values[j].Count {
					return r.Values[i].Count > r.Values[j].Count
				}
				return r.Values[i].Value < r.Values[j].Value
			})
			r.OtherValues = t.other
		}
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Severity != b.Severity {
			return a.Severity > b.Severity
		}
		if a.Resource != b.Resource {
			return a.Resource < b.Resource
		}
		return fmt.Sprint(a.Code, a.Path, a.Message) < fmt.Sprint(b.Code, b.Path, b.Message)
	})
	types := make([]string, 0, len(stats))
	for t := range stats {
		types = append(types, t)
	}
	sort.Strings(types)
	for _, t := range types {
		s := stats[t]
		clean := s.clean
		out = append(out, Record{Kind: "summary", RunID: runID, Time: now, Source: source, Query: query, Resource: t,
			Seen: s.seen, Skipped: s.skipped, Clean: &clean, Examples: s.examples, Samples: s.samples})
	}
	for _, r := range profileRecords(prof, c.ProfileMaxDistinct, c.ProfileSkip) {
		r.RunID, r.Time, r.Source, r.Query = runID, now, source, query
		if c.CountsOnly {
			r = withoutData(r)
		}
		out = append(out, r)
	}
	for _, r := range mappingRecords(maps) {
		r.RunID, r.Time, r.Source, r.Query = runID, now, source, query
		if c.CountsOnly {
			r = withoutData(r)
		}
		out = append(out, r)
	}
	return out
}
