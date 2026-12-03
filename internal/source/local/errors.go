package local

import (
	"fmt"
	"strings"
)

// RowLoadError aggregates row-level write failures for a single table load.
// Duplicate-key failures are counted rather than listed individually, since
// the common case is the same source key repeated many times.
//
// It never holds a value from a row: a key such as a patient number would
// otherwise end up in the logs, since the caller logs the error.
type RowLoadError struct {
	Table            string
	Failed           []error // non-duplicate row failures
	DuplicateKeys    int
	DuplicateKeyName string // the id_field whose values were duplicated
}

func (e *RowLoadError) Error() string {
	var parts []string
	if len(e.Failed) > 0 {
		parts = append(parts, fmt.Sprintf("%d row(s) failed (first: %s)", len(e.Failed), e.Failed[0]))
	}
	if e.DuplicateKeys > 0 {
		parts = append(parts, fmt.Sprintf("%d row(s) skipped with a duplicate %s", e.DuplicateKeys, e.DuplicateKeyName))
	}
	return fmt.Sprintf("table %s: %s", e.Table, strings.Join(parts, "; "))
}

// empty reports whether the error carries no failures at all.
func (e *RowLoadError) empty() bool {
	return e == nil || (len(e.Failed) == 0 && e.DuplicateKeys == 0)
}

// addFailure records a non-duplicate row failure.
func (e *RowLoadError) addFailure(err error) {
	e.Failed = append(e.Failed, err)
}

// addDuplicate counts a row skipped because its keyField value was already loaded.
func (e *RowLoadError) addDuplicate(keyField string) {
	e.DuplicateKeys++
	e.DuplicateKeyName = keyField
}
