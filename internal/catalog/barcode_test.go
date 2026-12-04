package catalog_test

import (
	"strings"
	"testing"

	"github.com/rflpazini/retroheat/internal/catalog"
)

func TestNormalizeGTIN(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in, want string
		ok       bool
	}{
		// Silent Hill 2 and its Greatest Hits reprint, as printed and as eBay
		// reports them.
		{"000002000107", "0000002000107", true},
		{"0000002000107", "0000002000107", true},
		{"000002000114", "0000002000114", true},
		// A Japanese (JAN) or European code keeps its 13 digits.
		{"4900000000047", "4900000000047", true},
		{"000002000108", "", false}, // one digit misread
		{"01234567890", "", false},  // a digit short
		{"0 00002 00010 7", "", false},
		{"", "", false},
	}
	for _, c := range cases {
		got, ok := catalog.NormalizeGTIN(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("NormalizeGTIN(%q) = %q, %v; want %q, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

// Barcodes live only in the database: a catalog file that lists them is
// refused, so CI turns a code away before it reaches the public repo.
func TestLoadRefusesABarcodesList(t *testing.T) {
	t.Parallel()
	dir := writeCatalog(t, map[string]string{"ps2.yaml": `platform: ps2
games:
  - id: silent-hill-2-ps2
    title: "Silent Hill 2"
    ebay: {query: "Silent Hill 2 PS2"}
    barcodes:
      - {code: "2000000000015"}
`})
	_, err := catalog.Load(dir)
	if err == nil || !strings.Contains(err.Error(), "database") {
		t.Errorf("Load = %v; want barcodes refused, pointing at the database", err)
	}
	// The refusal ends up in a public CI log: it must not quote the code.
	if err != nil && strings.Contains(err.Error(), "2000000000015") {
		t.Errorf("the refusal quotes the code: %v", err)
	}
}
