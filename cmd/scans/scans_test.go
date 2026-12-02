package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/rflpazini/retroheat/internal/catalog"
	"github.com/rflpazini/retroheat/internal/provider"
	"github.com/rflpazini/retroheat/internal/provider/ebay"
	"github.com/rflpazini/retroheat/internal/scanned"
)

var now = time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)

const month = 30 * 24 * time.Hour

var curated = []catalog.Game{
	{ID: "silent-hill-2-ps2", Title: "Silent Hill 2", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Variant: catalog.VariantNone,
		Ebay: catalog.EbayHints{Query: "Silent Hill 2 PS2", Negative: []string{"silent hill 3"}}, Barcodes: []catalog.Barcode{{Code: "083717200253"}}},
	{ID: "silent-hill-3-ps2", Title: "Silent Hill 3", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Variant: catalog.VariantNone,
		Ebay: catalog.EbayHints{Query: "Silent Hill 3 PS2", Negative: []string{"silent hill 2"}}},
	{ID: "f-zero-gx-gamecube", Title: "F-Zero GX", Platform: catalog.GameCube, Region: catalog.RegionNTSCU, Variant: catalog.VariantNone,
		Ebay: catalog.EbayHints{Query: "F-Zero GX GameCube"}},
}

type answers map[string]struct {
	res ebay.Resolution
	err error
}

func (a answers) ResolveCode(_ context.Context, code string) (ebay.Resolution, error) {
	got, ok := a[code]
	if !ok {
		return ebay.Resolution{}, &ebay.Unresolved{Reason: "no eBay US listing carries this code"}
	}
	return got.res, got.err
}

func TestQueueLooksUpEachUnknownCodeOnce(t *testing.T) {
	t.Parallel()
	store := scanned.Empty()
	store.Codes["0045496830236"] = scanned.Code{Status: scanned.Unresolved, Checked: "2026-11-25"}
	store.Codes["0711719826613"] = scanned.Code{Status: scanned.Added, GameID: "x-ps3", Checked: "2026-11-01"}
	got := queue([]string{
		"4902370504729",  // unknown, Japanese
		"083717200253",   // already on Silent Hill 2
		"4902370504729",  // asked twice
		"0045496830236",  // unresolved a week ago: waits
		"0711719826613",  // settled
		"12345",          // not a barcode
		" 083717200505 ", // unknown, with spaces
	}, curated, store, now, month)
	want := []string{"4902370504729", "0083717200505"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("queue = %v, want %v", got, want)
	}
}

func TestApplyMatchesACuratedGameAndKeepsTheEdition(t *testing.T) {
	t.Parallel()
	store := scanned.Empty()
	o := apply(&store, curated, ebay.Resolution{Code: "0083717200505", EPID: "9190", ProductTitle: "Silent Hill 2 [Greatest Hits] (PlayStation 2, 2002)",
		Name: "Silent Hill 2", Platform: catalog.PS2, Variant: catalog.VariantGreatestHits, Region: catalog.RegionNTSCU}, "2026-12-02")
	if o.Status != scanned.Matched || o.GameID != "silent-hill-2-ps2" {
		t.Fatalf("outcome = %+v, want a match to Silent Hill 2", o)
	}
	c := store.Codes["0083717200505"]
	if c.Variant != catalog.VariantGreatestHits || c.EPID != "9190" || c.Checked != "2026-12-02" {
		t.Errorf("recorded %+v", c)
	}
	if len(store.Games) != 0 {
		t.Error("a match must not add a game")
	}
}

func TestApplyAddsAGameTheCatalogLacks(t *testing.T) {
	t.Parallel()
	store := scanned.Empty()
	o := apply(&store, curated, ebay.Resolution{Code: "4902370504729", EPID: "42", ProductTitle: "Battle Stadium D.O.N (Nintendo GameCube, 2006)",
		Name: "Battle Stadium D.O.N", Platform: catalog.GameCube, Variant: catalog.VariantNone, Region: catalog.RegionNTSCJ, Year: 2006}, "2026-12-02")
	if o.Status != scanned.Added || o.GameID != "battle-stadium-d-o-n-gamecube" {
		t.Fatalf("outcome = %+v", o)
	}
	g := store.Games[0]
	if g.Region != catalog.RegionNTSCJ || g.GTIN != "4902370504729" || g.Year != 2006 || !strings.Contains(g.Query, `(gamecube, "game cube")`) {
		t.Errorf("added %+v", g)
	}
	// The merged catalog must still be valid for the collector to run.
	if err := catalog.Validate(scanned.Merge(curated, store)); err != nil {
		t.Errorf("the added game makes the catalog invalid: %v", err)
	}
}

func TestApplyNeverGuessesBetweenTwoGames(t *testing.T) {
	t.Parallel()
	loose := []catalog.Game{
		{ID: "silent-hill-ps2", Title: "Silent Hill", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Variant: catalog.VariantNone, Ebay: catalog.EbayHints{Query: "Silent Hill PS2"}},
		{ID: "silent-hill-origins-ps2", Title: "Silent Hill Origins", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Variant: catalog.VariantNone, Ebay: catalog.EbayHints{Query: "Silent Hill Origins PS2"}},
	}
	store := scanned.Empty()
	o := apply(&store, loose, ebay.Resolution{Code: "0083717200510", ProductTitle: "Silent Hill Collection Origins (PlayStation 2, 2008)",
		Name: "Silent Hill Collection Origins", Platform: catalog.PS2, Region: catalog.RegionNTSCU}, "2026-12-02")
	if o.Status != scanned.Unresolved || !strings.Contains(o.Note, "silent-hill-ps2") || !strings.Contains(o.Note, "silent-hill-origins-ps2") {
		t.Errorf("outcome = %+v, want the candidates named and nothing matched", o)
	}
}

func TestNewIDStaysUniqueAndValid(t *testing.T) {
	t.Parallel()
	res := ebay.Resolution{Name: "Pokémon Colosseum & Friends", Platform: catalog.GameCube, Region: catalog.RegionNTSCJ}
	if got := newID(res, map[string]bool{}); got != "pokemon-colosseum-and-friends-gamecube" {
		t.Errorf("id = %q", got)
	}
	taken := map[string]bool{"pokemon-colosseum-and-friends-gamecube": true}
	if got := newID(res, taken); got != "pokemon-colosseum-and-friends-ntsc-j-gamecube" {
		t.Errorf("id with the plain one taken = %q", got)
	}
	taken["pokemon-colosseum-and-friends-ntsc-j-gamecube"] = true
	if got := newID(res, taken); got != "pokemon-colosseum-and-friends-2-gamecube" {
		t.Errorf("id with both taken = %q", got)
	}
}

func TestLookupSpendsTheBudgetAndStopsWhenRateLimited(t *testing.T) {
	t.Parallel()
	src := answers{
		"0083717200505": {res: ebay.Resolution{Code: "0083717200505", ProductTitle: "Silent Hill 2 [Greatest Hits] (PlayStation 2, 2002)", Name: "Silent Hill 2", Platform: catalog.PS2, Variant: catalog.VariantGreatestHits}},
		"0711719826613": {err: provider.ErrRateLimited},
	}
	store := scanned.Empty()
	done, waiting, err := lookup(context.Background(), src, &store, curated, []string{"0083717200505", "0045496830236", "0711719826613", "4902370504729"}, 4, "2026-12-02")
	if err != nil || len(done) != 2 || waiting != 2 {
		t.Fatalf("budget 4: done %d, waiting %d, err %v; want 2 lookups, 2 left", len(done), waiting, err)
	}
	if store.Codes["0045496830236"].Status != scanned.Unresolved {
		t.Error("an unresolved answer is recorded like any other")
	}

	store = scanned.Empty()
	done, waiting, err = lookup(context.Background(), src, &store, curated, []string{"0711719826613", "4902370504729"}, 100, "2026-12-02")
	if !errors.Is(err, provider.ErrRateLimited) || len(done) != 0 || waiting != 2 {
		t.Errorf("rate limited: done %d, waiting %d, err %v", len(done), waiting, err)
	}
	if _, ok := store.Codes["0711719826613"]; ok {
		t.Error("a code eBay did not answer for must stay queued, not recorded")
	}
}

func TestParseCodesReadsPriceChecksListOrPlainLines(t *testing.T) {
	t.Parallel()
	csv := "barcode,game_id,title\n0083717200253,silent-hill-2-ps2,Silent Hill 2\n4902370504729,,\n"
	got, err := parseCodes(strings.NewReader(csv))
	if err != nil || strings.Join(got, ",") != "0083717200253,4902370504729" {
		t.Errorf("csv: %v, %v", got, err)
	}
	got, err = parseCodes(strings.NewReader("083717200253\n\n4902370504729\n"))
	if err != nil || strings.Join(got, ",") != "083717200253,4902370504729" {
		t.Errorf("lines: %v, %v", got, err)
	}
}
