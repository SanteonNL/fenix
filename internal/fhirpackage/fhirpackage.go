// Package fhirpackage loads FHIR NPM packages (package.tgz, as built by the
// HL7 IG Publisher and served by package registries such as
// packages.fhir.org and packages.simplifier.net) into a local cache, and
// lists the resources they contain.
//
// A package is taken from a registry (name + version) or from a local file:
// a .tgz or an already extracted folder. Registry packages are cached per
// name#version and never downloaded again; a local .tgz is cached per content
// hash, so a rebuilt package is picked up automatically. Dependencies listed
// in package.json can be followed.
package fhirpackage

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/rs/zerolog"
)

// DefaultRegistry is used when a package reference names no registry.
const DefaultRegistry = "https://packages.fhir.org"

// DefaultExclude are dependencies not followed unless a reference lists its own
// exclude: the FHIR core package is large and its definitions are built in.
var DefaultExclude = []string{"hl7.fhir.r4.core"}

// Ref says where one package comes from.
type Ref struct {
	Name     string   // package name, e.g. santeon.sim-on-fhir (registry packages)
	Version  string   // exact version, e.g. 0.1.0 (registry packages)
	Registry string   // registry base URL; DefaultRegistry when empty
	TokenEnv string   // optional env var with a bearer token for the registry
	File     string   // local .tgz or extracted folder; when set, Name/Version are read from its package.json
	Follow   bool     // also load the dependencies in its package.json, recursively
	Exclude  []string // dependency names not followed; nil means DefaultExclude
	Use      []string // what the caller feeds the resources into; carried through unchanged
}

// Package is one loaded package.
type Package struct {
	Name, Version string
	Dir           string   // folder holding the resource .json files (the package/ folder)
	Dependency    bool     // loaded because another package depends on it
	Use           []string // the Ref's Use; empty for dependencies
	Dependencies  map[string]string
	Cached        bool // Dir is a folder of the loader's cache, which never changes: its index is kept (see Index)
}

// Loader loads packages into a cache folder.
type Loader struct {
	CacheDir string
	Client   *http.Client
	Log      zerolog.Logger
}

// NewLoader returns a loader that caches into cacheDir.
func NewLoader(cacheDir string, log zerolog.Logger) *Loader {
	return &Loader{CacheDir: cacheDir, Client: &http.Client{Timeout: 5 * time.Minute}, Log: log}
}

// Load loads every reference and, where asked, their dependencies. A package
// that is reached twice is loaded once. A reference that fails is an error; a
// dependency that fails is logged and skipped.
func (l *Loader) Load(ctx context.Context, refs []Ref) ([]Package, error) {
	var out []Package
	seen := map[string]bool{} // package name
	var errs []string
	for _, ref := range refs {
		p, err := l.one(ctx, ref)
		if err != nil {
			errs = append(errs, err.Error())
			continue
		}
		if seen[p.Name] {
			l.Log.Warn().Str("package", p.Name+"#"+p.Version).Msg("Package listed twice, loading it once")
			continue
		}
		seen[p.Name] = true
		p.Use = ref.Use
		out = append(out, p)
		if ref.Follow {
			out = append(out, l.dependencies(ctx, p, ref, seen)...)
		}
	}
	if len(errs) > 0 {
		return out, fmt.Errorf("%s", strings.Join(errs, "; "))
	}
	return out, nil
}

// dependencies loads the dependencies of p breadth first, skipping excluded and
// already loaded names. Breadth first means the version a package asks for
// itself wins over the version a dependency of it asks for.
func (l *Loader) dependencies(ctx context.Context, p Package, root Ref, seen map[string]bool) []Package {
	exclude := root.Exclude
	if exclude == nil {
		exclude = DefaultExclude
	}
	var out []Package
	queue := []Package{p}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		names := make([]string, 0, len(cur.Dependencies))
		for n := range cur.Dependencies {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, name := range names {
			if seen[name] || contains(exclude, name) {
				continue
			}
			seen[name] = true // also when it fails: the first version asked for is the one tried
			version := cur.Dependencies[name]
			dep, err := l.one(ctx, Ref{Name: name, Version: version, Registry: root.Registry, TokenEnv: root.TokenEnv})
			if err != nil {
				l.Log.Warn().Err(err).Str("package", cur.Name).Str("dependency", name+"#"+version).Msg("Skipping package dependency")
				continue
			}
			dep.Dependency = true
			out = append(out, dep)
			queue = append(queue, dep)
		}
	}
	return out
}

func (l *Loader) one(ctx context.Context, ref Ref) (Package, error) {
	if ref.File != "" {
		return l.fromFile(ref.File)
	}
	if ref.Name == "" || ref.Version == "" {
		return Package{}, fmt.Errorf("package needs name and version, or file")
	}
	return l.fromRegistry(ctx, ref)
}

// fromFile loads a local .tgz (extracted into the cache by content hash) or an extracted folder.
func (l *Loader) fromFile(path string) (Package, error) {
	info, err := os.Stat(path)
	if err != nil {
		return Package{}, fmt.Errorf("package file: %w", err)
	}
	if info.IsDir() {
		dir := path
		if st, err := os.Stat(filepath.Join(path, "package")); err == nil && st.IsDir() {
			dir = filepath.Join(path, "package")
		}
		return readPackage(dir)
	}
	sum, err := fileHash(path)
	if err != nil {
		return Package{}, err
	}
	dest := filepath.Join(l.CacheDir, "file-"+sum[:16])
	if _, err := os.Stat(filepath.Join(dest, "package", "package.json")); err != nil {
		f, err := os.Open(path)
		if err != nil {
			return Package{}, err
		}
		defer f.Close()
		if err := extractInto(f, dest); err != nil {
			return Package{}, fmt.Errorf("extract %s: %w", path, err)
		}
	}
	return cachedPackage(filepath.Join(dest, "package"))
}

// cachedPackage reads a package from the loader's cache: a folder per name#version
// or per content hash, so its contents never change and its index can be kept.
func cachedPackage(dir string) (Package, error) {
	p, err := readPackage(dir)
	p.Cached = err == nil
	return p, err
}

// fromRegistry downloads name#version from the registry unless it is cached.
func (l *Loader) fromRegistry(ctx context.Context, ref Ref) (Package, error) {
	if strings.ContainsAny(ref.Version, "x*^~ ") || ref.Version == "current" || ref.Version == "dev" {
		return Package{}, fmt.Errorf("%s#%s: only exact versions can be loaded", ref.Name, ref.Version)
	}
	if err := validateCacheFolderPart("name", ref.Name); err != nil {
		return Package{}, err
	}
	if err := validateCacheFolderPart("version", ref.Version); err != nil {
		return Package{}, err
	}
	dest := filepath.Join(l.CacheDir, ref.Name+"#"+ref.Version)
	if _, err := os.Stat(filepath.Join(dest, "package", "package.json")); err == nil {
		return cachedPackage(filepath.Join(dest, "package"))
	}
	registry := strings.TrimRight(ref.Registry, "/")
	if registry == "" {
		registry = DefaultRegistry
	}
	url := registry + "/" + ref.Name + "/" + ref.Version
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return Package{}, err
	}
	req.Header.Set("Accept", "application/tar+gzip, application/gzip, application/octet-stream")
	if ref.TokenEnv != "" {
		token := os.Getenv(ref.TokenEnv)
		if token == "" {
			return Package{}, fmt.Errorf("%s#%s: env var %s (registry token) is empty", ref.Name, ref.Version, ref.TokenEnv)
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
	l.Log.Info().Str("package", ref.Name+"#"+ref.Version).Str("url", url).Msg("Downloading FHIR package")
	resp, err := l.Client.Do(req)
	if err != nil {
		return Package{}, fmt.Errorf("download %s: %w", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Package{}, fmt.Errorf("download %s: HTTP %d", url, resp.StatusCode)
	}
	if err := extractInto(resp.Body, dest); err != nil {
		return Package{}, fmt.Errorf("extract %s: %w", url, err)
	}
	return cachedPackage(filepath.Join(dest, "package"))
}

// cacheFolderPartPattern is what a package name or version may hold: they
// become a cache folder name, which is removed and replaced on download.
var cacheFolderPartPattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// validateCacheFolderPart refuses a package name or version (kind says which)
// that could leave the cache folder, such as "..", or a path separator. Names
// and versions of dependencies come from a downloaded package.json.
func validateCacheFolderPart(kind, value string) error {
	if !cacheFolderPartPattern.MatchString(value) || strings.Contains(value, "..") {
		return fmt.Errorf("package %s %q may only hold letters, digits, '.', '_' and '-', and no '..'", kind, value)
	}
	return nil
}

// extractInto extracts a package .tgz into dest, through a temporary folder so
// an interrupted extraction never leaves a half-filled cache entry behind.
func extractInto(r io.Reader, dest string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(filepath.Dir(dest), ".extract-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	if err := untar(r, tmp); err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(tmp, "package", "package.json")); err != nil {
		return fmt.Errorf("not a FHIR package: no package/package.json")
	}
	_ = os.RemoveAll(dest)
	return os.Rename(tmp, dest)
}

func untar(r io.Reader, dest string) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	root := filepath.Clean(dest) + string(os.PathSeparator)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if h.Typeflag != tar.TypeReg {
			continue // folders are created as needed; links and others are not followed
		}
		target := filepath.Join(dest, filepath.FromSlash(h.Name))
		if !strings.HasPrefix(target, root) {
			return fmt.Errorf("entry %q points outside the package", h.Name)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, tr)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
	}
}

func readPackage(dir string) (Package, error) {
	data, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return Package{}, fmt.Errorf("%s: no package.json: %w", dir, err)
	}
	var pj struct {
		Name         string            `json:"name"`
		Version      string            `json:"version"`
		Dependencies map[string]string `json:"dependencies"`
	}
	if err := json.Unmarshal(data, &pj); err != nil {
		return Package{}, fmt.Errorf("%s/package.json: %w", dir, err)
	}
	return Package{Name: pj.Name, Version: pj.Version, Dir: dir, Dependencies: pj.Dependencies}, nil
}

func fileHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// Resources lists the resource files of a package by resource type. Only the
// top folder is read (examples and other sub folders are left out), and
// package.json / .index.json are skipped. It comes from the package's index
// (see Index), so a cached package is not read file by file.
func (p Package) Resources() (map[string][]string, error) {
	idx, err := p.Index()
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, e := range idx {
		if e.Wrapped {
			continue // {"valueSet": {...}}: no resourceType of its own
		}
		out[e.ResourceType] = append(out[e.ResourceType], filepath.Join(p.Dir, e.File))
	}
	for t := range out {
		sort.Strings(out[t])
	}
	return out, nil
}

// IndexEntry is one resource file of a package: what a conformance store
// indexes it by, without its contents.
type IndexEntry struct {
	File         string `json:"file"` // file name inside the package folder
	ResourceType string `json:"resourceType"`
	ID           string `json:"id,omitempty"`
	URL          string `json:"url,omitempty"`
	Version      string `json:"version,omitempty"`
	Name         string `json:"name,omitempty"`
	Status       string `json:"status,omitempty"`
	Wrapped      bool   `json:"wrapped,omitempty"` // the resource is wrapped as {"valueSet": {...}}; the fields above are of the inner one
}

// indexFile holds a cached package's index, next to its package/ folder.
// indexVersion changes whenever IndexEntry does, so an older index is rebuilt.
const (
	indexFile    = ".fenix-index.json"
	indexVersion = 1
)

type indexDoc struct {
	Version int          `json:"version"`
	Entries []IndexEntry `json:"entries"`
}

// Index lists the resource files of the package (the top folder, as
// Resources). Building it reads every file; for a cached package it is built
// once and kept next to the package, so a later start reads one file instead
// of thousands (hl7.terminology.r4 has over 4000). A cache folder never
// changes: name#version, or the content hash of a local .tgz.
func (p Package) Index() ([]IndexEntry, error) {
	keep := filepath.Join(filepath.Dir(p.Dir), indexFile)
	if p.Cached {
		if data, err := os.ReadFile(keep); err == nil {
			var doc indexDoc
			if json.Unmarshal(data, &doc) == nil && doc.Version == indexVersion {
				return doc.Entries, nil
			}
		}
	}
	idx, err := buildIndex(p.Dir)
	if err != nil {
		return nil, err
	}
	if p.Cached {
		if data, err := json.Marshal(indexDoc{Version: indexVersion, Entries: idx}); err == nil {
			// through a temp file, so a reader never sees half an index; failing to keep it only costs speed
			tmp := keep + ".tmp"
			if os.WriteFile(tmp, data, 0o644) == nil {
				_ = os.Rename(tmp, keep)
			}
		}
	}
	return idx, nil
}

func buildIndex(dir string) ([]IndexEntry, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	type head struct {
		ResourceType string          `json:"resourceType"`
		ID           string          `json:"id"`
		URL          string          `json:"url"`
		Version      string          `json:"version"`
		Name         string          `json:"name"`
		Status       string          `json:"status"`
		ValueSet     json.RawMessage `json:"valueSet"`
	}
	var out []IndexEntry
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(name), ".json") || name == "package.json" || strings.HasPrefix(name, ".") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		var h head
		if json.Unmarshal(data, &h) != nil {
			continue
		}
		wrapped := false
		if h.ResourceType == "" && len(h.ValueSet) > 0 {
			var inner head
			if json.Unmarshal(h.ValueSet, &inner) != nil {
				continue
			}
			h, wrapped = inner, true
		}
		if h.ResourceType == "" {
			continue
		}
		out = append(out, IndexEntry{File: name, ResourceType: h.ResourceType, ID: h.ID, URL: h.URL, Version: h.Version,
			Name: h.Name, Status: h.Status, Wrapped: wrapped})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].File < out[j].File })
	return out, nil
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
