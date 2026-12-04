package pipeline_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/rflpazini/retroheat/internal/catalog"
	"github.com/rflpazini/retroheat/internal/pipeline"
	"github.com/rflpazini/retroheat/internal/provider/fake"
	"github.com/rflpazini/retroheat/internal/scanned"
	"github.com/rflpazini/retroheat/internal/snapshot"
)

// The game the scan job added is part of the catalog the site serves:
// searchable and priced like a shelf-only entry. Its code is the database's.
func TestRunServesWhatTheScanJobFound(t *testing.T) {
	t.Parallel()
	dataDir, catalogDir := setup(t)
	store := scanned.Empty()
	store.Games = []scanned.Game{{ID: "uncharted-2-among-thieves-ps3", Title: "Uncharted 2: Among Thieves", Platform: catalog.PS3, Region: catalog.RegionNTSCU,
		Variant: catalog.VariantNone, Year: 2009, Query: `Uncharted 2 Among Thieves (ps3, "playstation 3")`}}
	if err := scanned.Write(dataDir, store); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(dataDir, scanned.FileName))

	if _, err := pipeline.Run(context.Background(), opts(dataDir, catalogDir, fake.New(runDay))); err != nil {
		t.Fatal(err)
	}

	var cat snapshot.Catalog
	readJSON(t, filepath.Join(dataDir, "catalog.json"), &cat)
	i := slices.IndexFunc(cat.Games, func(g snapshot.CatalogGame) bool { return g.ID == "uncharted-2-among-thieves-ps3" })
	if i < 0 || !cat.Games[i].ShelfOnly || cat.Games[i].Platform != catalog.PS3 {
		t.Fatalf("catalog.json does not carry the scanned game as shelf-only: %+v", cat.Games)
	}

	ps3, err := snapshot.ReadLatest(dataDir, catalog.PS3)
	if err != nil {
		t.Fatal(err)
	}
	if len(ps3.Games) != 1 || !ps3.Games[0].ShelfOnly || ps3.Games[0].Prices.CIB == nil {
		t.Errorf("the scanned game is not priced on its platform's board: %+v", ps3.Games)
	}

	// The collector reads the store; only the scan job writes it.
	after, _ := os.ReadFile(filepath.Join(dataDir, scanned.FileName))
	if string(before) != string(after) {
		t.Error("the collector rewrote scanned.json")
	}
}
