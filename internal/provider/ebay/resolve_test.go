package ebay_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/rflpazini/retroheat/internal/catalog"
	"github.com/rflpazini/retroheat/internal/provider/ebay"
)

func TestParseProductReadsAGameFromAnEBayProduct(t *testing.T) {
	t.Parallel()
	cases := []struct {
		title    string
		gtins    []string
		code     string
		name     string
		platform catalog.Platform
		variant  catalog.Variant
		year     int
	}{
		{"Silent Hill 2 (PlayStation 2, 2001)", []string{"0000002000107"}, "0000002000107", "Silent Hill 2", catalog.PS2, catalog.VariantNone, 2001},
		{"Silent Hill 2 [Greatest Hits] (PlayStation 2, 2002)", []string{"000002000114"}, "0000002000114", "Silent Hill 2", catalog.PS2, catalog.VariantGreatestHits, 2002},
		{"Uncharted 2: Among Thieves - Greatest Hits (Sony PlayStation 3, 2009)", []string{"000002000152"}, "0000002000152", "Uncharted 2: Among Thieves", catalog.PS3, catalog.VariantGreatestHits, 2009},
		{"F-Zero GX (Nintendo GameCube, 2003)", []string{"4900000000030"}, "4900000000030", "F-Zero GX", catalog.GameCube, catalog.VariantNone, 2003},
		{"Pokemon Emerald (Nintendo Game Boy Advance, 2005)", []string{"0000002000060"}, "0000002000060", "Pokemon Emerald", catalog.GBA, catalog.VariantNone, 2005},
		{"Super Mario 64 (Nintendo 64)", []string{"00000002000084"}, "0000002000084", "Super Mario 64", catalog.N64, catalog.VariantNone, 0},
		// Synthetic codes: only the platform reading is under test.
		{"Super Metroid (Super Nintendo, 1994)", []string{"000000000017"}, "0000000000017", "Super Metroid", catalog.SNES, catalog.VariantNone, 1994},
		{"Super Mario Kart (Super Nintendo Entertainment System, 1992)", []string{"000000000024"}, "0000000000024", "Super Mario Kart", catalog.SNES, catalog.VariantNone, 1992},
		{"Super Mario World SNES (Super Nintendo, 1991)", []string{"000000000031"}, "0000000000031", "Super Mario World", catalog.SNES, catalog.VariantNone, 1991},
	}
	for _, c := range cases {
		got, why := ebay.ParseProduct(ebay.Product{Title: c.title, GTINs: c.gtins}, c.code)
		if why != "" {
			t.Errorf("%q: not read (%s)", c.title, why)
			continue
		}
		if got.Name != c.name || got.Platform != c.platform || got.Variant != c.variant || got.Year != c.year {
			t.Errorf("%q = %q %s %s %d, want %q %s %s %d", c.title, got.Name, got.Platform, got.Variant, got.Year, c.name, c.platform, c.variant, c.year)
		}
	}
}

func TestParseProductSaysWhyItCannotPlaceACode(t *testing.T) {
	t.Parallel()
	cases := []struct {
		p    ebay.Product
		code string
		want string
	}{
		{ebay.Product{Title: "Sonic the Hedgehog 2 (Sega Genesis, 1992)", GTINs: []string{"000000000048"}}, "0000000000048", "platform not tracked yet: Sega Genesis"},
		{ebay.Product{Title: "Silent Hill 2 (PlayStation 2, 2001)", GTINs: []string{"0000002000114"}}, "0000002000107", "does not list this code"},
		{ebay.Product{Title: "", GTINs: []string{"0000002000107"}}, "0000002000107", "no title"},
		{ebay.Product{Title: "Memory Card", GTINs: []string{"0000002000107"}}, "0000002000107", "no platform"},
	}
	for _, c := range cases {
		if _, why := ebay.ParseProduct(c.p, c.code); !strings.Contains(why, c.want) {
			t.Errorf("%q: reason %q, want it to say %q", c.p.Title, why, c.want)
		}
	}
}

// A search by code finds listings on two products; the one most of them
// point at is read, which costs two calls in all.
const searchByCode = `{"total": 4, "itemSummaries": [
 {"itemId": "v1|1|0", "title": "Silent Hill 2 PS2 Black Label Complete CIB", "epid": "5611", "price": {"value": "89.99", "currency": "USD"}},
 {"itemId": "v1|2|0", "title": "Silent Hill 2 PlayStation 2 Complete", "epid": "5611", "price": {"value": "95.00", "currency": "USD"}},
 {"itemId": "v1|3|0", "title": "Silent Hill 2 PS2 lot", "epid": "7777", "price": {"value": "40.00", "currency": "USD"}},
 {"itemId": "v1|4|0", "title": "Silent Hill 2 PS2 CIB", "price": {"value": "92.00", "currency": "USD"}}
]}`

func TestResolveCodeReadsTheBestAttestedProduct(t *testing.T) {
	t.Parallel()
	c, calls := harvestServer(t, map[string]string{
		"/buy/browse/v1/item_summary/search": searchByCode,
		"/buy/browse/v1/item/v1|1|0":         blackLabelItem,
	})
	got, err := c.ResolveCode(context.Background(), "000002000107")
	if err != nil {
		t.Fatal(err)
	}
	want := ebay.Resolution{Code: "0000002000107", EPID: "5611", ProductTitle: "Silent Hill 2 (PlayStation 2, 2001)", Name: "Silent Hill 2", Platform: catalog.PS2, Variant: catalog.VariantNone, Region: catalog.RegionNTSCU, Year: 2001, Listings: 4}
	if got != want {
		t.Errorf("ResolveCode = %+v, want %+v", got, want)
	}
	if len(*calls) != 2 {
		t.Fatalf("calls = %v, want one search and one item read", *calls)
	}
	if !strings.Contains((*calls)[0], "gtin=0000002000107") || strings.Contains((*calls)[0], "q=") {
		t.Errorf("search %q, want it by code and not by words", (*calls)[0])
	}
	// Identifying a box looks at listings from anywhere; only prices keep to US ones.
	if strings.Contains((*calls)[0], "itemLocationCountry") {
		t.Errorf("search %q filters by location; imports would never resolve", (*calls)[0])
	}
}

func TestResolveCodeAnswersUnresolvedWithoutAFault(t *testing.T) {
	t.Parallel()
	c, calls := harvestServer(t, map[string]string{"/buy/browse/v1/item_summary/search": `{"total": 0, "itemSummaries": []}`})
	_, err := c.ResolveCode(context.Background(), "4900000000023")
	var u *ebay.Unresolved
	if !errors.As(err, &u) || !strings.Contains(u.Reason, "no eBay US listing") {
		t.Fatalf("err = %v, want an Unresolved answer", err)
	}
	if len(*calls) != 1 {
		t.Errorf("calls = %v, want just the search", *calls)
	}
	if _, err := c.ResolveCode(context.Background(), "12345"); !errors.As(err, &u) {
		t.Errorf("a malformed code should be refused without a call, got %v", err)
	}
}

func TestEntriesFoundByBarcodeAreSearchedByIt(t *testing.T) {
	t.Parallel()
	c, calls := harvestServer(t, map[string]string{"/buy/browse/v1/item_summary/search": searchByCode})
	g := catalog.Game{ID: "silent-hill-2-ps2", Title: "Silent Hill 2", Platform: catalog.PS2, Region: catalog.RegionNTSCU,
		Ebay: catalog.EbayHints{Query: "Silent Hill 2 (ps2, \"playstation 2\")", GTIN: "0000002000107"}}
	s, err := c.Listings(context.Background(), g)
	if err != nil {
		t.Fatal(err)
	}
	if s.Query != "gtin:0000002000107" || len(s.Listings) != 4 {
		t.Errorf("sample = %q with %d listings", s.Query, len(s.Listings))
	}
	if !c.HasWideSearch(g) {
		t.Fatal("an entry searched by code should widen to its words")
	}
	w, err := c.WideListings(context.Background(), g)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(w.Query, "Silent Hill 2") {
		t.Errorf("wide search %q, want the entry's words", w.Query)
	}
	if !strings.Contains((*calls)[0], "gtin=") || !strings.Contains((*calls)[1], "q=") {
		t.Errorf("calls = %v", *calls)
	}
}

func TestRegionOfReadsTheTitleThenTheCode(t *testing.T) {
	t.Parallel()
	cases := []struct {
		code, title string
		want        catalog.Region
	}{
		{"0000002000107", "Silent Hill 2 (PlayStation 2, 2001)", catalog.RegionNTSCU},
		{"4900000000023", "Battle Stadium D.O.N (Nintendo GameCube, 2006)", catalog.RegionNTSCJ},
		{"0000002009025", "God of War PAL (PlayStation 2, 2005)", catalog.RegionPAL},
		{"0000002000060", "Mother 3 Japan Import (Game Boy Advance, 2006)", catalog.RegionNTSCJ},
		{"2000002009023", "Burnout 3 (PlayStation 2, 2004)", catalog.RegionPAL},
		{"7890000000017", "Some Game (PlayStation 2, 2004)", catalog.RegionNTSCU},
		{"0000002000084", "Super Mario 64 Made in Japan (Nintendo 64)", catalog.RegionNTSCU},
	}
	for _, c := range cases {
		if got := ebay.RegionOf(c.code, c.title); got != c.want {
			t.Errorf("RegionOf(%s, %q) = %s, want %s", c.code, c.title, got, c.want)
		}
	}
}
