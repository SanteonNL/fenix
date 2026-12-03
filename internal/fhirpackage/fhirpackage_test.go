package fhirpackage

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

// makeTgz builds a package .tgz from name -> content.
func makeTgz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, content := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(content)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func igPackage(t *testing.T) []byte {
	return makeTgz(t, map[string]string{
		"package/package.json":               `{"name":"santeon.test","version":"0.1.0","dependencies":{"hl7.fhir.r4.core":"4.0.1","dep.one":"1.0.0"}}`,
		"package/ValueSet-a.json":            `{"resourceType":"ValueSet","id":"a","url":"https://ex.org/ValueSet/a"}`,
		"package/StructureDefinition-p.json": `{"resourceType":"StructureDefinition","id":"p","url":"https://ex.org/StructureDefinition/p"}`,
		"package/.index.json":                `{"index-version":1}`,
		"package/example/Patient-x.json":     `{"resourceType":"Patient","id":"x"}`,
	})
}

func TestLoadFromFileAndResources(t *testing.T) {
	dir := t.TempDir()
	tgz := filepath.Join(dir, "package.tgz")
	if err := os.WriteFile(tgz, igPackage(t), 0o644); err != nil {
		t.Fatal(err)
	}
	l := NewLoader(filepath.Join(dir, "cache"), zerolog.Nop())
	pkgs, err := l.Load(context.Background(), []Ref{{File: tgz, Use: []string{"valueSets"}}})
	if err != nil {
		t.Fatal(err)
	}
	if len(pkgs) != 1 || pkgs[0].Name != "santeon.test" || pkgs[0].Version != "0.1.0" || pkgs[0].Use[0] != "valueSets" {
		t.Fatalf("got %+v", pkgs)
	}
	res, err := pkgs[0].Resources()
	if err != nil {
		t.Fatal(err)
	}
	if len(res["ValueSet"]) != 1 || len(res["StructureDefinition"]) != 1 || len(res["Patient"]) != 0 {
		t.Fatalf("examples and index files must be left out, got %v", res)
	}
	// loading again uses the cache entry for the same content
	if _, err := l.Load(context.Background(), []Ref{{File: tgz}}); err != nil {
		t.Fatal(err)
	}
}

// A cached package keeps its index next to it: the next start reads that one file,
// not the package's resource files. A folder outside the cache gets no index file.
func TestIndexIsKeptForACachedPackage(t *testing.T) {
	dir := t.TempDir()
	tgz := filepath.Join(dir, "package.tgz")
	if err := os.WriteFile(tgz, igPackage(t), 0o644); err != nil {
		t.Fatal(err)
	}
	l := NewLoader(filepath.Join(dir, "cache"), zerolog.Nop())
	pkgs, err := l.Load(context.Background(), []Ref{{File: tgz}})
	if err != nil {
		t.Fatal(err)
	}
	p := pkgs[0]
	if !p.Cached {
		t.Fatal("a package extracted into the cache is Cached")
	}
	idx, err := p.Index()
	if err != nil || len(idx) != 2 {
		t.Fatalf("index = %+v, %v; want the ValueSet and the StructureDefinition", idx, err)
	}
	if idx[0].File != "StructureDefinition-p.json" || idx[0].URL != "https://ex.org/StructureDefinition/p" || idx[1].ResourceType != "ValueSet" || idx[1].ID != "a" {
		t.Errorf("index entries: %+v", idx)
	}
	kept := filepath.Join(filepath.Dir(p.Dir), indexFile)
	if _, err := os.Stat(kept); err != nil {
		t.Fatalf("index not kept: %v", err)
	}

	// the kept index is used: a resource file that is gone does not change it
	if err := os.Remove(filepath.Join(p.Dir, "ValueSet-a.json")); err != nil {
		t.Fatal(err)
	}
	again, _ := p.Index()
	if len(again) != 2 {
		t.Errorf("second Index read the files again instead of the kept index: %+v", again)
	}

	// an older index format is rebuilt
	if err := os.WriteFile(kept, []byte(`{"version":0,"entries":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if rebuilt, _ := p.Index(); len(rebuilt) != 1 {
		t.Errorf("index of an old version must be rebuilt from the files: %+v", rebuilt)
	}

	// a plain folder (not the cache) is indexed, but nothing is written into it
	plain := Package{Dir: filepath.Join(dir, "plain")}
	if err := os.MkdirAll(plain.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(plain.Dir, "CodeSystem-c.json"), []byte(`{"resourceType":"CodeSystem","id":"c","url":"u"}`), 0o644)
	_ = os.WriteFile(filepath.Join(plain.Dir, "ValueSet-w.json"), []byte(`{"valueSet":{"resourceType":"ValueSet","id":"w","url":"w"}}`), 0o644)
	pi, _ := plain.Index()
	if len(pi) != 2 || !pi[1].Wrapped || pi[1].ResourceType != "ValueSet" {
		t.Errorf("plain folder index: %+v", pi)
	}
	if _, err := os.Stat(filepath.Join(dir, indexFile)); err == nil {
		t.Error("an index was written outside the cache")
	}
}

func TestLoadFromRegistryWithDependencies(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		switch r.URL.Path {
		case "/santeon.test/0.1.0":
			if r.Header.Get("Authorization") != "Bearer secret" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write(igPackage(t))
		case "/dep.one/1.0.0":
			_, _ = w.Write(makeTgz(t, map[string]string{
				"package/package.json":      `{"name":"dep.one","version":"1.0.0"}`,
				"package/CodeSystem-c.json": `{"resourceType":"CodeSystem","id":"c","url":"https://ex.org/cs"}`,
			}))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	t.Setenv("REG_TOKEN", "secret")

	cache := t.TempDir()
	l := NewLoader(cache, zerolog.Nop())
	pkgs, err := l.Load(context.Background(), []Ref{{Name: "santeon.test", Version: "0.1.0", Registry: srv.URL, TokenEnv: "REG_TOKEN", Follow: true}})
	if err != nil {
		t.Fatal(err)
	}
	if len(pkgs) != 2 || pkgs[1].Name != "dep.one" || !pkgs[1].Dependency {
		t.Fatalf("got %+v", pkgs)
	}
	for _, p := range paths {
		if strings.Contains(p, "hl7.fhir.r4.core") {
			t.Fatal("the core package is excluded by default")
		}
	}
	// second load is served from the cache: no new downloads
	n := len(paths)
	if _, err := l.Load(context.Background(), []Ref{{Name: "santeon.test", Version: "0.1.0", Registry: srv.URL, TokenEnv: "REG_TOKEN", Follow: true}}); err != nil {
		t.Fatal(err)
	}
	if len(paths) != n {
		t.Fatalf("expected no downloads from cache, got %v", paths[n:])
	}
}

func TestRefusesUnsafePackages(t *testing.T) {
	l := NewLoader(t.TempDir(), zerolog.Nop())
	evil := makeTgz(t, map[string]string{"package/package.json": `{"name":"x","version":"1"}`, "../escape.json": "{}"})
	if err := extractInto(bytes.NewReader(evil), filepath.Join(l.CacheDir, "x")); err == nil {
		t.Fatal("an entry outside the package must be refused")
	}
	if _, err := l.Load(context.Background(), []Ref{{Name: "x", Version: "1.0.x"}}); err == nil {
		t.Fatal("wildcard versions must be refused")
	}
}

// A dependency name or version from a downloaded package.json becomes a cache
// folder that is removed before extraction: one that could leave the cache
// must be refused before anything is downloaded or removed.
func TestRefusesDependencyNamesThatLeaveTheCache(t *testing.T) {
	var requestedPaths []string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requestedPaths = append(requestedPaths, request.URL.Path)
		if request.URL.Path == "/santeon.parent/1.0.0" {
			_, _ = writer.Write(makeTgz(t, map[string]string{
				"package/package.json": `{"name":"santeon.parent","version":"1.0.0","dependencies":{"../victim":"1.0.0","safe.name":"../../victim","other/name":"1.0.0"}}`,
			}))
			return
		}
		writer.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	parentDirectory := t.TempDir()
	victimDirectory := filepath.Join(parentDirectory, "victim#1.0.0")
	if err := os.MkdirAll(victimDirectory, 0o755); err != nil {
		t.Fatal(err)
	}
	loader := NewLoader(filepath.Join(parentDirectory, "cache"), zerolog.Nop())
	packages, err := loader.Load(context.Background(), []Ref{{Name: "santeon.parent", Version: "1.0.0", Registry: server.URL, Follow: true}})
	if err != nil {
		t.Fatal(err)
	}
	if len(packages) != 1 {
		t.Fatalf("got %d packages, want only the parent", len(packages))
	}
	if len(requestedPaths) != 1 {
		t.Fatalf("unsafe dependencies were requested: %v", requestedPaths[1:])
	}
	if _, err := os.Stat(victimDirectory); err != nil {
		t.Fatalf("a folder outside the cache was touched: %v", err)
	}

	for _, ref := range []Ref{{Name: "..", Version: "1.0.0"}, {Name: "ok", Version: `..\x`}, {Name: "a/b", Version: "1.0.0"}} {
		if _, err := loader.Load(context.Background(), []Ref{ref}); err == nil {
			t.Errorf("Load(%q#%q) must be refused", ref.Name, ref.Version)
		}
	}
}
