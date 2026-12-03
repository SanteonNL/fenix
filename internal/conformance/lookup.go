package conformance

import (
	"encoding/json"
	"fmt"
	"strings"
)

// CodeInfo is one concept of a loaded CodeSystem, as CodeSystem/$lookup and
// CodeSystem/$validate-code report it.
type CodeInfo struct {
	System, Version, Name string // of the CodeSystem
	Content               string // CodeSystem.content: complete, fragment, ...
	Code, Display         string
	Definition            string // concept.definition
	Designations          []Designation
	Properties            []Property
}

// Designation is one CodeSystem.concept.designation.
type Designation struct {
	Language string          `json:"language,omitempty"`
	Use      json.RawMessage `json:"use,omitempty"` // Coding
	Value    string          `json:"value"`
}

// Property is one CodeSystem.concept.property: its code and its value[x] as
// it stands in the CodeSystem ("valueDateTime": "2002-04-01").
type Property struct {
	Code      string
	ValueType string          // e.g. valueDateTime, valueCode
	Value     json.RawMessage // the JSON value
}

// Text returns the property value as text (a string value unquoted).
func (p Property) Text() string {
	var s string
	if json.Unmarshal(p.Value, &s) == nil {
		return s
	}
	return string(p.Value)
}

// Property returns the text value of the first property with this code, "" when absent.
func (c CodeInfo) Property(code string) string {
	for _, p := range c.Properties {
		if p.Code == code {
			return p.Text()
		}
	}
	return ""
}

// Retired reports whether the concept is no longer valid: status retired/inactive/deprecated, or inactive true.
func (c CodeInfo) Retired() bool {
	switch strings.ToLower(c.Property("status")) {
	case "retired", "inactive", "deprecated":
		return true
	}
	return c.Property("inactive") == "true"
}

type codeIndex struct {
	name, content string
	concepts      map[string]*CodeInfo
}

// ErrCodeSystemNotLoaded is returned by LookupCode for a code system the store does not hold.
type ErrCodeSystemNotLoaded struct{ Ref string }

func (e ErrCodeSystemNotLoaded) Error() string {
	return fmt.Sprintf("CodeSystem %s is not loaded", e.Ref)
}

// LookupCode returns the concept code of the CodeSystem a reference points at
// ("url", "url|version" or "CodeSystem/<id>"). found is false when the
// CodeSystem is loaded but does not hold the code; for a CodeSystem that is
// not complete (content fragment) that does not mean the code does not exist:
// see CodeInfo.Content (returned with found false too).
func (s *Store) LookupCode(ref, code string) (info *CodeInfo, found bool, err error) {
	e, ok := s.Resolve("CodeSystem", ref)
	if !ok {
		return nil, false, ErrCodeSystemNotLoaded{Ref: ref}
	}
	idx, err := s.codeIndex(e)
	if err != nil {
		return nil, false, err
	}
	if c, ok := idx.concepts[code]; ok {
		return c, true, nil
	}
	return &CodeInfo{System: e.URL, Version: e.Version, Name: idx.name, Content: idx.content, Code: code}, false, nil
}

// codeIndex parses a CodeSystem once into {code: concept}, nested concepts included.
func (s *Store) codeIndex(e *Entry) (*codeIndex, error) {
	if v, ok := s.codeSystems.Load(e); ok {
		return v.(*codeIndex), nil
	}
	raw, err := e.Content()
	if err != nil {
		return nil, fmt.Errorf("CodeSystem %s: %w", e.URL, err)
	}
	type concept struct {
		Code        string                       `json:"code"`
		Display     string                       `json:"display"`
		Definition  string                       `json:"definition"`
		Designation []Designation                `json:"designation"`
		Property    []map[string]json.RawMessage `json:"property"`
		Concept     []json.RawMessage            `json:"concept"`
	}
	var doc struct {
		Name    string            `json:"name"`
		Content string            `json:"content"`
		Concept []json.RawMessage `json:"concept"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("CodeSystem %s: %w", e.URL, err)
	}
	if doc.Content == "" {
		doc.Content = "complete"
	}
	idx := &codeIndex{name: doc.Name, content: doc.Content, concepts: map[string]*CodeInfo{}}
	var walk func([]json.RawMessage) error
	walk = func(list []json.RawMessage) error {
		for _, r := range list {
			var c concept
			if err := json.Unmarshal(r, &c); err != nil {
				return fmt.Errorf("CodeSystem %s: %w", e.URL, err)
			}
			info := &CodeInfo{System: e.URL, Version: e.Version, Name: doc.Name, Content: doc.Content,
				Code: c.Code, Display: c.Display, Definition: c.Definition, Designations: c.Designation}
			for _, p := range c.Property {
				var pc string
				_ = json.Unmarshal(p["code"], &pc)
				for k, v := range p {
					if strings.HasPrefix(k, "value") {
						info.Properties = append(info.Properties, Property{Code: pc, ValueType: k, Value: v})
					}
				}
			}
			if _, dup := idx.concepts[c.Code]; !dup {
				idx.concepts[c.Code] = info
			}
			if err := walk(c.Concept); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(doc.Concept); err != nil {
		return nil, err
	}
	s.codeSystems.Store(e, idx)
	return idx, nil
}
