package scanned_test

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/rflpazini/retroheat/internal/catalog"
	"github.com/rflpazini/retroheat/internal/scanned"
)

func sample() scanned.File {
	f := scanned.Empty()
	f.AsOf = "2026-12-02"
	f.Games = []scanned.Game{
		{ID: "okage-shadow-king-ps2", Title: "Okage: Shadow King", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Variant: catalog.VariantNone, Year: 2001, Query: `Okage: Shadow King (ps2, "playstation 2")`},
		{ID: "battle-stadium-don-gamecube", Title: "Battle Stadium D.O.N", Platform: catalog.GameCube, Region: catalog.RegionNTSCJ, Variant: catalog.VariantNone, Year: 2006, Query: `Battle Stadium D.O.N (gamecube, "game cube")`},
	}
	return f
}

// aCode is any run of digits as long as a barcode.
var aCode = regexp.MustCompile(`\d{12,14}`)

func TestStoreRoundTripsAndWritesTheSameBytes(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := scanned.Write(dir, sample()); err != nil {
		t.Fatal(err)
	}
	first, _ := os.ReadFile(filepath.Join(dir, scanned.FileName))
	f, err := scanned.Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Games) != 2 || f.Games[0].ID != "battle-stadium-don-gamecube" || f.Games[1].Year != 2001 {
		t.Fatalf("read back %+v", f)
	}
	if err := scanned.Write(dir, f); err != nil {
		t.Fatal(err)
	}
	second, _ := os.ReadFile(filepath.Join(dir, scanned.FileName))
	if string(first) != string(second) {
		t.Error("an unchanged store wrote different bytes; the scrape job would commit a spurious diff")
	}
	if !strings.Contains(string(first), `"schema": 2`) {
		t.Errorf("written as %s", first)
	}
	// A site built before the move reads codes from here: an empty map
	// leaves every code unknown to it instead of breaking the page.
	if !strings.Contains(string(first), `"codes": {}`) {
		t.Errorf("written without an empty codes map: %s", first)
	}
}

func TestReadWithNoStoreIsEmptyAndAnotherSchemaIsRefused(t *testing.T) {
	t.Parallel()
	f, err := scanned.Read(t.TempDir())
	if err != nil || len(f.Games) != 0 {
		t.Fatalf("missing store: %+v, %v", f, err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, scanned.FileName), []byte(`{"schema": 99, "games": []}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := scanned.Read(dir); err == nil {
		t.Error("a store of another schema must not be misread")
	}
	if err := os.WriteFile(filepath.Join(dir, scanned.FileName), []byte(`{`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := scanned.Read(dir); err == nil {
		t.Error("a broken store must not read as empty")
	}
}

// The store before barcodes moved to the database (schema 1) listed every
// code it had looked up and priced its games by one. It is still read, so
// the first run after the move does not fail, and written back without them.
func TestAStoreThatStillListsCodesIsReadWithoutThem(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	old := `{
 "schema": 1,
 "as_of": "2026-12-01",
 "codes": {
  "2000000000015": {"status": "added", "game_id": "okage-shadow-king-ps2", "checked": "2026-12-01"},
  "2000000000022": {"status": "unresolved", "reason": "no product", "checked": "2026-12-01"}
 },
 "games": [{"id": "okage-shadow-king-ps2", "title": "Okage: Shadow King", "platform": "ps2", "region": "NTSC-U", "variant": "none", "query": "Okage Shadow King ps2", "gtin": "2000000000015"}]
}`
	if err := os.WriteFile(filepath.Join(dir, scanned.FileName), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := scanned.Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Games) != 1 || f.Games[0].Query != "Okage Shadow King ps2" {
		t.Fatalf("read %+v", f)
	}
	if err := scanned.Write(dir, f); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, scanned.FileName))
	if c := aCode.Find(data); c != nil {
		t.Errorf("the rewritten store names a code (%s):\n%s", c, data)
	}
}

// The scanned games join the catalog as shelf-only entries priced by their
// keyword search, never by a code; the curated catalog wins any id both have.
func TestMergeAddsTheScannedGamesAndTheCuratedCatalogWins(t *testing.T) {
	t.Parallel()
	curated := []catalog.Game{
		{ID: "silent-hill-2-ps2", Title: "Silent Hill 2", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Variant: catalog.VariantNone, Ebay: catalog.EbayHints{Query: "Silent Hill 2 PS2"}},
	}
	got := scanned.Merge(curated, sample())
	if len(got) != 3 {
		t.Fatalf("merged %d games, want the curated one and the two scanned", len(got))
	}
	don := got[1]
	if don.ID != "battle-stadium-don-gamecube" || !don.ShelfOnly || don.Region != catalog.RegionNTSCJ || don.Info == nil || don.Info.Year != 2006 {
		t.Errorf("scanned game = %+v", don)
	}
	if !reflect.DeepEqual(don.Ebay, catalog.EbayHints{Query: `Battle Stadium D.O.N (gamecube, "game cube")`}) {
		t.Errorf("priced by %+v, want its keyword search only", don.Ebay)
	}
	if err := catalog.Validate(got); err != nil {
		t.Errorf("merged catalog does not validate: %v", err)
	}

	// A person adds the same game by hand: the hand-written entry stands.
	curated = append(curated, catalog.Game{ID: "battle-stadium-don-gamecube", Title: "Battle Stadium D.O.N", Platform: catalog.GameCube,
		Region: catalog.RegionNTSCJ, Variant: catalog.VariantNone, Ebay: catalog.EbayHints{Query: "Battle Stadium DON gamecube"}})
	got = scanned.Merge(curated, sample())
	if len(got) != 3 || got[1].ShelfOnly || got[1].Ebay.Query != "Battle Stadium DON gamecube" {
		t.Fatalf("the curated entry should replace the scanned one: %+v", got)
	}

	// A scanned game of a platform the catalog does not serve waits.
	f := sample()
	f.Games = append(f.Games, scanned.Game{ID: "halo-2-xbox", Title: "Halo 2", Platform: "xbox", Query: "Halo 2 xbox"})
	if got := scanned.Merge(nil, f); len(got) != 2 {
		t.Errorf("merged %d games, want the two of served platforms", len(got))
	}
}
