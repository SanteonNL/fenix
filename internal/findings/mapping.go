package findings

import (
	"sort"
	"strings"
)

// maxMappedCodes is the number of distinct (code, target, status) combinations
// kept per element; beyond that the occurrences are only counted (OtherValues).
const maxMappedCodes = 500

// MappingNote is one source code at one element that went through a concept map.
type MappingNote struct {
	Path   string // element, e.g. "Patient.gender" or "Observation.code.coding.code"
	Code   string // the source code
	Target string // what it became
	Status string // valid | mapped | default | none
}

// MappedCode is how often one source code was turned into one target, in a mapping record.
type MappedCode struct {
	Code   string `json:"code"`
	Target string `json:"target,omitempty"`
	Status string `json:"status"` // valid: already a target code; mapped: an explicit mapping; default: the map's fallback; none: left as it is
	Count  int    `json:"count"`  // occurrences
}

type mappedKey struct{ code, target, status string }

type mappingTally struct {
	resource string
	codes    map[mappedKey]int
	other    int
}

// AddMappings counts the codes of one resource that went through a concept map.
// A code counts once per occurrence, so a resource with two codings under one
// element counts twice.
func (c *Collector) AddMappings(resourceType string, notes []MappingNote) {
	if len(notes) == 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.maps == nil {
		c.maps = map[string]*mappingTally{}
	}
	for _, n := range notes {
		t := c.maps[n.Path]
		if t == nil {
			t = &mappingTally{resource: resourceType, codes: map[mappedKey]int{}}
			c.maps[n.Path] = t
		}
		k := mappedKey{n.Code, n.Target, n.Status}
		if _, known := t.codes[k]; known || len(t.codes) < maxMappedCodes {
			t.codes[k]++
		} else {
			t.other++
		}
	}
}

// mappingRecords turns the counted mappings into one record per element, ordered
// by path; the codes most frequent first. Count is all occurrences.
func mappingRecords(maps map[string]*mappingTally) []Record {
	paths := make([]string, 0, len(maps))
	for p := range maps {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	out := make([]Record, 0, len(paths))
	for _, p := range paths {
		t := maps[p]
		res := t.resource
		if res == "" {
			res = strings.SplitN(p, ".", 2)[0]
		}
		rec := Record{Kind: "mapping", Resource: res, Path: p, OtherValues: t.other, Count: t.other}
		for k, n := range t.codes {
			rec.Mapped = append(rec.Mapped, MappedCode{Code: k.code, Target: k.target, Status: k.status, Count: n})
			rec.Count += n
		}
		sort.Slice(rec.Mapped, func(i, j int) bool {
			a, b := rec.Mapped[i], rec.Mapped[j]
			if a.Count != b.Count {
				return a.Count > b.Count
			}
			if a.Code != b.Code {
				return a.Code < b.Code
			}
			return a.Target < b.Target
		})
		out = append(out, rec)
	}
	return out
}
