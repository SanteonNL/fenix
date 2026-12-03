package converter

import (
	"reflect"
	"testing"
)

func TestSplitStatements(t *testing.T) {
	tests := []struct {
		name string
		sql  string
		want []string
	}{
		{
			name: "statements and comment lines",
			sql:  "-- header\nSELECT 1;\n\n-- second\nSELECT 2;",
			want: []string{"SELECT 1", "SELECT 2"},
		},
		{
			name: "semicolon inside a string literal",
			sql:  "SELECT * FROM t WHERE id = 'x'';DROP TABLE t;--'",
			want: []string{"SELECT * FROM t WHERE id = 'x'';DROP TABLE t;--'"},
		},
		{
			name: "comment marker inside a string literal on its own line",
			sql:  "SELECT * FROM t WHERE id = 'a\n-- b' AND 1=1",
			want: []string{"SELECT * FROM t WHERE id = 'a\n-- b' AND 1=1"},
		},
		{
			name: "semicolon inside a quoted identifier",
			sql:  `SELECT "a;b" FROM t; SELECT 2`,
			want: []string{`SELECT "a;b" FROM t`, "SELECT 2"},
		},
		{
			name: "trailing comment",
			sql:  "SELECT 1 -- one; not a statement\n;",
			want: []string{"SELECT 1"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SplitStatements(tt.sql); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("SplitStatements(%q)\n got  %q\n want %q", tt.sql, got, tt.want)
			}
		})
	}
}
