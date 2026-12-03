package scanned_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rflpazini/retroheat/internal/catalog"
	"github.com/rflpazini/retroheat/internal/scanned"
)

var today = time.Date(2026, 12, 2, 9, 23, 0, 0, time.UTC)

func sample() scanned.File {
	f := scanned.Empty()
	f.AsOf = "2026-12-02"
	f.Codes["0000002000114"] = scanned.Code{Status: scanned.Matched, GameID: "silent-hill-2-ps2", Variant: catalog.VariantGreatestHits, EPID: "9190", Product: "Silent Hill 2 [Greatest Hits] (PlayStation 2, 2002)", Checked: "2026-12-02"}
	f.Codes["4900000000023"] = scanned.Code{Status: scanned.Added, GameID: "battle-stadium-don-gamecube", EPID: "42", Product: "Battle Stadium D.O.N (Nintendo GameCube, 2006)", Checked: "2026-12-02"}
	f.Codes["0000002000077"] = scanned.Code{Status: scanned.Unresolved, Reason: "platform not tracked yet: Super Nintendo", Product: "Super Metroid (Super Nintendo, 1994)", Checked: "2026-11-01"}
	f.Games = []scanned.Game{{ID: "battle-stadium-don-gamecube", Title: "Battle Stadium D.O.N", Platform: catalog.GameCube, Region: catalog.RegionNTSCJ, Variant: catalog.VariantNone, Year: 2006, Query: `Battle Stadium D.O.N (gamecube, "game cube")`, GTIN: "4900000000023"}}
	return f
}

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
	if len(f.Codes) != 3 || len(f.Games) != 1 || f.Codes["4900000000023"].GameID != "battle-stadium-don-gamecube" {
		t.Fatalf("read back %+v", f)
	}
	if err := scanned.Write(dir, f); err != nil {
		t.Fatal(err)
	}
	second, _ := os.ReadFile(filepath.Join(dir, scanned.FileName))
	if string(first) != string(second) {
		t.Error("an unchanged store wrote different bytes; the scrape job would commit a spurious diff")
	}
}

func TestReadWithNoStoreIsEmptyAndAnotherSchemaIsRefused(t *testing.T) {
	t.Parallel()
	f, err := scanned.Read(t.TempDir())
	if err != nil || len(f.Codes) != 0 {
		t.Fatalf("missing store: %+v, %v", f, err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, scanned.FileName), []byte(`{"schema": 99, "codes": {}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := scanned.Read(dir); err == nil {
		t.Error("a store of another schema must not be misread")
	}
}

func TestDueAsksOnceAndRetriesOnlyTheUnresolvedLater(t *testing.T) {
	t.Parallel()
	f := sample()
	month := 30 * 24 * time.Hour
	if !f.Due("0000002000015", today, month) {
		t.Error("a code never asked is due")
	}
	if f.Due("0000002000114", today, month) || f.Due("4900000000023", today, month) {
		t.Error("a matched or added code is settled")
	}
	if !f.Due("0000002000077", today, month) {
		t.Error("an unresolved code asked a month ago is due again")
	}
	if f.Due("0000002000077", time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC), month) {
		t.Error("an unresolved code asked recently waits")
	}
}

func TestMergeAddsGamesAndCodesAndTheCuratedCatalogWins(t *testing.T) {
	t.Parallel()
	curated := []catalog.Game{
		{ID: "silent-hill-2-ps2", Title: "Silent Hill 2", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Variant: catalog.VariantNone,
			Barcodes: []catalog.Barcode{{Code: "000002000107"}}, Ebay: catalog.EbayHints{Query: "Silent Hill 2 PS2"}},
	}
	got := scanned.Merge(curated, sample())
	if len(got) != 2 {
		t.Fatalf("merged %d games, want the curated one and the scanned one", len(got))
	}
	sh := got[0]
	if len(sh.Barcodes) != 2 || sh.Barcodes[1] != (catalog.Barcode{Code: "0000002000114", Variant: catalog.VariantGreatestHits}) {
		t.Errorf("curated barcodes = %+v, want the Greatest Hits code added", sh.Barcodes)
	}
	if len(curated[0].Barcodes) != 1 {
		t.Error("Merge changed the caller's catalog")
	}
	don := got[1]
	if !don.ShelfOnly || don.Ebay.GTIN != "4900000000023" || don.Region != catalog.RegionNTSCJ || don.Info == nil || don.Info.Year != 2006 {
		t.Errorf("scanned game = %+v", don)
	}
	if len(don.Barcodes) != 1 || don.Barcodes[0].Code != "4900000000023" {
		t.Errorf("scanned game barcodes = %+v", don.Barcodes)
	}
	if err := catalog.Validate(got); err != nil {
		t.Errorf("merged catalog does not validate: %v", err)
	}

	// A person adds the same game and code by hand: the hand-written entry
	// stands and nothing is listed twice.
	curated = append(curated, catalog.Game{ID: "battle-stadium-don-gamecube", Title: "Battle Stadium D.O.N", Platform: catalog.GameCube,
		Region: catalog.RegionNTSCJ, Variant: catalog.VariantNone, Barcodes: []catalog.Barcode{{Code: "4900000000023"}},
		Ebay: catalog.EbayHints{Query: "Battle Stadium DON gamecube"}})
	got = scanned.Merge(curated, sample())
	if len(got) != 2 || got[1].ShelfOnly {
		t.Fatalf("the curated entry should replace the scanned one: %+v", got)
	}
	if err := catalog.Validate(got); err != nil {
		t.Errorf("a hand-added duplicate made the catalog invalid: %v", err)
	}
}
