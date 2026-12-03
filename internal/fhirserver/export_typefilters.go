package fhirserver

import (
	"reflect"
	"sort"
	"strings"
)

// Several _typeFilter values for one resource type are alternatives (Bulk Data):
// a resource is exported when it matches any of them. The sb-ibd export, for
// one, filters Procedure on the scopie codes of k312 and on the IBD ValueSet of
// k363. Each resource must still be converted only once (or its findings would
// be counted twice), so a batch runs one search on what the filters share, and
// the rest of every filter is applied in Go, keeping what matches any of them.

// sharedParams are the params every filter has with the same value: what one
// search can apply to all of them. One filter is its own shared part; none is nil.
func sharedParams(filters []map[string]string) map[string]string {
	if len(filters) == 0 {
		return nil
	}
	if len(filters) == 1 {
		return filters[0]
	}
	out := map[string]string{}
	for k, v := range filters[0] {
		shared := true
		for _, f := range filters[1:] {
			if w, ok := f[k]; !ok || w != v {
				shared = false
				break
			}
		}
		if shared {
			out[k] = v
		}
	}
	return out
}

// anyOfFilters keeps, in order, the resources that match at least one filter.
// The shared params were already applied by the search and are not checked again.
func anyOfFilters(resourceType string, filters []map[string]string, resources []interface{}, lookup searchParamLookup, deps filterDeps) []interface{} {
	if len(filters) < 2 || len(resources) == 0 {
		return resources
	}
	shared := sharedParams(filters)
	applied := make(map[string]bool, len(shared))
	for k := range shared {
		applied[k] = true
	}
	keep := make([]bool, len(resources))
	for _, f := range filters {
		matched := filterUnwiredParams(resourceType, f, applied, resources, lookup, deps)
		// matched is a subsequence of resources, in the same order
		j := 0
		for i, r := range resources {
			if j < len(matched) && sameResource(r, matched[j]) {
				keep[i] = true
				j++
			}
		}
	}
	out := make([]interface{}, 0, len(resources))
	for i, r := range resources {
		if keep[i] {
			out = append(out, r)
		}
	}
	return out
}

// sameResource reports whether a and b are the same resource value (not merely equal).
func sameResource(a, b interface{}) bool {
	va, vb := reflect.ValueOf(a), reflect.ValueOf(b)
	if va.Kind() != vb.Kind() {
		return false
	}
	switch va.Kind() {
	case reflect.Map, reflect.Pointer, reflect.Slice:
		return va.Pointer() == vb.Pointer()
	}
	return reflect.DeepEqual(a, b)
}

// typeFilterString writes one filter as "param=value&..." with the params sorted.
func typeFilterString(f map[string]string) string {
	keys := make([]string, 0, len(f))
	for k := range f {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = k + "=" + f[k]
	}
	return strings.Join(parts, "&")
}
