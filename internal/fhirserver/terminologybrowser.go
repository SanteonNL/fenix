package fhirserver

import (
	_ "embed"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/SanteonNL/fenix/internal/conformance"
)

//go:embed terminology_browser.html
var terminologyBrowserHTML []byte

// The terminology browser shows the CodeSystems and ValueSets the conformance store
// holds (folders, packages and their dependencies, and those built from sources):
//
//	GET /terminology                     the page
//	GET /api/terminology                 every CodeSystem and ValueSet, head only (no file is read)
//	GET /api/terminology/resource?type=CodeSystem&url=...&version=...   (or &id=...) one resource
//
// A ValueSet is expanded with the FHIR API itself (/r4/ValueSet/$expand), so the page
// shows exactly what :in / :not-in and $validate-code use.

// terminologyItem is one row of the list.
type terminologyItem struct {
	Type    string `json:"type"`
	ID      string `json:"id,omitempty"`
	URL     string `json:"url,omitempty"`
	Version string `json:"version,omitempty"`
	Name    string `json:"name,omitempty"`
	Status  string `json:"status,omitempty"`
	Origin  string `json:"origin"` // package name#version, "source <name>" or the folder it came from
}

// originLabels caches the label of each directory an entry was loaded from.
var originLabels sync.Map // dir -> label

// originLabel names where a resource was loaded from: the package (from the package.json
// next to it), the source whose conformance query built it, or else its folder.
func originLabel(origin string) string {
	if strings.HasSuffix(strings.ToLower(origin), ".sql") {
		// queries/<source>/conformance/<file>.sql
		if src := filepath.Base(filepath.Dir(filepath.Dir(origin))); src != "." && src != string(filepath.Separator) {
			return "source " + src
		}
		return origin
	}
	dir := filepath.Dir(origin)
	if v, ok := originLabels.Load(dir); ok {
		return v.(string)
	}
	label := dir
	if data, err := os.ReadFile(filepath.Join(dir, "package.json")); err == nil {
		var pkg struct{ Name, Version string }
		if json.Unmarshal(data, &pkg) == nil && pkg.Name != "" {
			label = pkg.Name + "#" + pkg.Version
		}
	} else if origin == "test" || dir == "." {
		label = origin
	}
	originLabels.Store(dir, label)
	return label
}

func (s *Server) handleTerminologyUI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(terminologyBrowserHTML)
}

func (s *Server) handleTerminologyList(w http.ResponseWriter, r *http.Request) {
	if s.conformance == nil {
		writeJSONError(w, "no conformance resources are loaded (configure inputs.packages, the terminology folders or a source with conformance queries)", http.StatusNotFound)
		return
	}
	items := []terminologyItem{}
	for _, t := range []string{"CodeSystem", "ValueSet"} {
		found, err := s.conformance.Search(t, map[string]string{})
		if err != nil {
			writeJSONError(w, err.Error(), http.StatusInternalServerError)
			return
		}
		for _, e := range found {
			items = append(items, terminologyItem{Type: t, ID: e.ID, URL: e.URL, Version: e.Version,
				Name: e.Name, Status: e.Status, Origin: originLabel(e.Origin)})
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
}

func (s *Server) handleTerminologyResource(w http.ResponseWriter, r *http.Request) {
	if s.conformance == nil {
		writeJSONError(w, "no conformance resources are loaded", http.StatusNotFound)
		return
	}
	q := r.URL.Query()
	t := q.Get("type")
	if t != "CodeSystem" && t != "ValueSet" {
		writeJSONError(w, "type must be CodeSystem or ValueSet", http.StatusBadRequest)
		return
	}
	var (
		e  *conformance.Entry
		ok bool
	)
	switch {
	case q.Get("url") != "":
		ref := q.Get("url")
		if v := q.Get("version"); v != "" {
			ref += "|" + v
		}
		e, ok = s.conformance.Resolve(t, ref)
	case q.Get("id") != "":
		e, ok = s.conformance.Read(t, q.Get("id"))
	}
	if !ok {
		writeJSONError(w, t+" not found", http.StatusNotFound)
		return
	}
	raw, err := e.Content()
	if err != nil {
		writeJSONError(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Fenix-Origin", originLabel(e.Origin))
	_, _ = w.Write(raw)
}

func writeJSONError(w http.ResponseWriter, msg string, status int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}
