// Tests which de-identification ruleset LoadDeidentRuleset gives for a configured path.
package config

import (
	"testing"

	"github.com/SanteonNL/fenix/internal/deident"
)

func TestLoadDeidentRulesetWithoutPathGivesTheEmbeddedDefault(t *testing.T) {
	ruleset, err := LoadDeidentRuleset("")
	if err != nil {
		t.Fatal(err)
	}
	defaultRuleset, err := deident.DefaultRuleset()
	if err != nil {
		t.Fatal(err)
	}
	if ruleset.Id != defaultRuleset.Id || len(ruleset.Rule) != len(defaultRuleset.Rule) || len(ruleset.Rule) == 0 {
		t.Errorf("ruleset %q with %d rules, want the embedded %q with %d rules", ruleset.Id, len(ruleset.Rule), defaultRuleset.Id, len(defaultRuleset.Rule))
	}
}

func TestLoadDeidentRulesetWithMissingFileFails(t *testing.T) {
	if _, err := LoadDeidentRuleset(t.TempDir() + "/missing.json"); err == nil {
		t.Error("a missing ruleset file must be an error, not the default")
	}
}
