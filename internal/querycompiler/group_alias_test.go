// Tests that group queries give every derived table an alias, which SQL
// Server and PostgreSQL before 16 require (SQLite does not, so the SQLite
// tests alone would not catch a missing one).
package querycompiler_test

import (
	"strings"
	"testing"
	"unicode"

	"github.com/SanteonNL/fenix/internal/querycompiler"
)

func TestGroupQueries_EveryDerivedTableHasAnAlias(t *testing.T) {
	compiler, err := querycompiler.New(groupConfig(t, "[status]"), sqlBaseDir)
	if err != nil {
		t.Fatal(err)
	}
	group, err := compiler.ResolveGroupMembersSQL("grouptest", "", []querycompiler.GroupFilter{
		{ResourceType: "Observation", Params: map[string]string{"status": "final"}},
		{ResourceType: "Patient"},
	})
	if err != nil {
		t.Fatal(err)
	}
	restricted, err := compiler.ResolveInGroup("grouptest", "", "Observation", map[string]string{"status": "final"}, group)
	if err != nil {
		t.Fatal(err)
	}

	queries := map[string]string{
		"group members":       group,
		"empty static group":  querycompiler.StaticGroupMembers(nil),
		"restricted to group": restricted[0].SQL,
	}
	for name, query := range queries {
		if missing := derivedTablesWithoutAlias(query); missing > 0 {
			t.Errorf("%s: %d derived table(s) without an alias:\n%s", name, missing, query)
		}
	}
}

// derivedTablesWithoutAlias counts the "FROM (" subqueries in query whose
// closing parenthesis is not followed by an alias. Quoted text is skipped.
func derivedTablesWithoutAlias(query string) int {
	missing := 0
	upperQuery := strings.ToUpper(query)
	for searchFrom := 0; ; {
		position := strings.Index(upperQuery[searchFrom:], "FROM (")
		if position < 0 {
			return missing
		}
		openParenthesis := searchFrom + position + len("FROM ")
		closeParenthesis := matchingParenthesis(query, openParenthesis)
		if closeParenthesis < 0 {
			return missing + 1
		}
		if !startsWithAlias(query[closeParenthesis+1:]) {
			missing++
		}
		searchFrom = openParenthesis + 1
	}
}

// matchingParenthesis returns the index of the parenthesis that closes the one
// at openParenthesis, or -1 when it is not closed.
func matchingParenthesis(query string, openParenthesis int) int {
	depth := 0
	inQuote := false
	for index := openParenthesis; index < len(query); index++ {
		switch character := query[index]; {
		case character == '\'':
			inQuote = !inQuote
		case inQuote:
		case character == '(':
			depth++
		case character == ')':
			depth--
			if depth == 0 {
				return index
			}
		}
	}
	return -1
}

// startsWithAlias reports whether text, after whitespace and an optional AS,
// starts with an identifier that is not a clause keyword.
func startsWithAlias(text string) bool {
	fields := strings.FieldsFunc(text, func(character rune) bool {
		return !(unicode.IsLetter(character) || unicode.IsDigit(character) || character == '_')
	})
	trimmed := strings.TrimLeftFunc(text, unicode.IsSpace)
	if len(fields) == 0 || !strings.HasPrefix(trimmed, fields[0]) {
		return false
	}
	word := strings.ToUpper(fields[0])
	if word == "AS" {
		return true
	}
	switch word {
	case "WHERE", "UNION", "JOIN", "ON", "GROUP", "ORDER", "LIMIT":
		return false
	}
	return true
}
