// Tests for building a Luscii source from its `tables` block. The Luscii API is never
// called. All names are synthetic.
package luscii

import (
	"strings"
	"testing"

	"github.com/SanteonNL/fenix/source"
	"github.com/rs/zerolog"
)

func TestLusciiSourceUsesBuiltInAddressAndTables(t *testing.T) {
	builtSource, err := constructor("luscii", lusciiConfig("luscii"), zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}

	lusciiSource := builtSource.(*Source)
	if lusciiSource.baseURL != DefaultBaseURL {
		t.Errorf("base URL = %q, want the built-in %q", lusciiSource.baseURL, DefaultBaseURL)
	}
	if len(lusciiSource.tables) != 1 || lusciiSource.tables[0].Endpoint != "/v1/alerts" {
		t.Fatalf("tables = %+v, want luscii_alerts from /v1/alerts", lusciiSource.tables)
	}
	if _, hasCareActions := lusciiSource.tables[0].Config.ListTables["careActions"]; !hasCareActions {
		t.Errorf("list table careActions not attached to luscii_alerts: %+v", lusciiSource.tables[0].Config)
	}
}

func TestUnknownApplicationStopsTheSource(t *testing.T) {
	_, err := constructor("zorgapp", lusciiConfig("zorgapp"), zerolog.Nop())
	if err == nil {
		t.Fatal("want an error for an unknown application, got nil")
	}
	for _, expected := range []string{`unknown application "zorgapp"`, "known applications: luscii"} {
		if !strings.Contains(err.Error(), expected) {
			t.Errorf("error %q does not mention %q", err, expected)
		}
	}
}

func TestTableWithFileInAPISourceStopsTheSource(t *testing.T) {
	config := lusciiConfig("luscii")
	config["tables"] = []source.TableSpec{{Name: "luscii_alerts", File: "alerts.json", PrimaryKey: "id"}}
	_, err := constructor("luscii", config, zerolog.Nop())
	if err == nil || !strings.Contains(err.Error(), "give the endpoint that fills this table") {
		t.Errorf("error = %v, want a hint to give an endpoint instead of a file", err)
	}
}

// lusciiConfig is the config of an api source with one table of alerts, whose care actions
// become a list table.
func lusciiConfig(application string) map[string]any {
	return map[string]any{
		"application": application,
		"api_key":     "test-key",
		"tables": []source.TableSpec{
			{Name: "luscii_alerts", Endpoint: "/v1/alerts", PrimaryKey: "id"},
			{Name: "luscii_alerts.careActions", PrimaryKey: "uuid"},
		},
	}
}
