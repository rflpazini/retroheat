package dataguard

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// Barcodes live only in the database: the site's barcodes.json and
// scanned.json may list none, and the guard says how many they list, never
// which.
func TestPublishedCodesRefusesAnyListedCode(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, barcodes, scanned string
		want                    []string
	}{
		{"empty index, no codes in the store", `{"as_of":"2026-12-03","codes":{}}`, `{"schema":2,"as_of":"2026-12-03","games":[]}`, nil},
		{"files not there", "", "", nil},
		{"a code in the index", `{"as_of":"x","codes":{"0000002001005":{"id":"a-ps2"},"0000002001012":{"id":"b-ps2"}}}`, "",
			[]string{"barcodes.json: lists 2 codes; barcodes live only in the database"}},
		{"a code in the store", "", `{"schema":1,"games":[],"codes":{"0000002001005":{"status":"matched","game_id":"a-ps2"}}}`,
			[]string{"scanned.json: lists 1 codes; barcodes live only in the database"}},
		{"an unreadable index", `{"codes":`, "", []string{"barcodes.json: is not readable JSON"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			for name, body := range map[string]string{"barcodes.json": c.barcodes, "scanned.json": c.scanned} {
				if body == "" {
					continue
				}
				if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got, err := PublishedCodes(dir)
			if err != nil {
				t.Fatal(err)
			}
			var lines []string
			for _, v := range got {
				lines = append(lines, v.String())
				if regexp.MustCompile(`\d{12,}`).MatchString(v.String()) {
					t.Errorf("a violation names a code: %s", v)
				}
			}
			if len(lines) != len(c.want) || (len(lines) > 0 && lines[0] != c.want[0]) {
				t.Errorf("violations = %q, want %q", lines, c.want)
			}
		})
	}
}
