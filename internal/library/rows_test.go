package library

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/rflpazini/retroheat/internal/catalog"
)

// The codes here are made up (20…: shops' own numbering, never on a box).
func rowsFixture() (curated, merged []catalog.Game, res Result) {
	curated = []catalog.Game{
		{ID: "test-alpha-ps2", Title: "Test Alpha", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Variant: catalog.VariantBlackLabel,
			Info: &catalog.Info{Year: 2004}, Barcodes: []catalog.Barcode{{Code: "2000000000015"}, {Code: "2000000000022", Variant: catalog.VariantGreatestHits}}},
		{ID: "test-beta-ps2", Title: "Test Beta", Platform: catalog.PS2, Region: catalog.RegionPAL, Variant: catalog.VariantNone},
	}
	// The scan job matched a box to Test Beta and added a game of its own.
	merged = append(slices.Clone(curated),
		catalog.Game{ID: "test-scanned-ps2", Title: "Test Scanned", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Variant: catalog.VariantNone, ShelfOnly: true,
			Barcodes: []catalog.Barcode{{Code: "2000000000039"}}})
	merged[1].Barcodes = []catalog.Barcode{{Code: "2000000000046"}}
	res = Result{Files: []File{
		{Platform: catalog.PS2, Games: []Game{
			// The library's own Test Alpha: its PAL box, and the catalog's code it
			// knows with a serial.
			{ID: "test-alpha-ps2", Title: "Test Alpha", Region: catalog.RegionNTSCU, Year: 2003, Releases: []Release{
				{Region: catalog.RegionNTSCU, Serial: "SLUS-00001", Codes: []string{"2000000000015"}, From: []string{"redump:1"}},
				{Region: catalog.RegionPAL, Serial: "SLES-00001", Codes: []string{"2000000000053"}, From: []string{"madb:9", "vgcollect:7"}},
			}},
			{ID: "test-gamma-ps2", Title: "Test Gamma", Year: 2001, Releases: []Release{
				// Released in Korea only: no region the site knows.
				{Serial: "SLKA-00001", Codes: []string{"2000000000060"}, From: []string{"madb:3"}},
				// A code the database already gives another game, by a scan.
				{Region: catalog.RegionNTSCJ, Codes: []string{"2000000000077"}, From: []string{"redump:4"}},
			}},
			{ID: "test-delta-ps2", Title: "Test Delta", Region: catalog.RegionNTSCJ, Releases: []Release{
				{Region: catalog.RegionNTSCJ, From: []string{"dat:5"}},
			}},
		}},
		// A platform the catalog does not have yet waits for it.
		{Platform: "xbox", Games: []Game{
			{ID: "test-epsilon-xbox", Title: "Test Epsilon", Region: catalog.RegionNTSCU, Releases: []Release{
				{Region: catalog.RegionNTSCU, Codes: []string{"2000000000084"}, From: []string{"vgcollect:8"}}}},
		}},
	}}
	return curated, merged, res
}

func TestRowsWriteEveryGameAndEachCodeOnceByWhoSaidSo(t *testing.T) {
	t.Parallel()
	curated, merged, res := rowsFixture()
	owned := map[string]string{"2000000000077": "test-other-ps2"}
	p := Rows(curated, merged, res, owned, "2026-12-03T12:00:00Z")

	games := map[string]GameRow{}
	for _, g := range p.Games {
		games[g.ID] = g
	}
	ids := slices.Sorted(func(yield func(string) bool) {
		for id := range games {
			if !yield(id) {
				return
			}
		}
	})
	if want := []string{"test-alpha-ps2", "test-beta-ps2", "test-delta-ps2", "test-gamma-ps2", "test-scanned-ps2"}; !slices.Equal(ids, want) {
		t.Fatalf("games = %v, want %v", ids, want)
	}
	if g := games["test-alpha-ps2"]; !g.InCatalog || g.Title != "Test Alpha" || *g.Region != catalog.RegionNTSCU || *g.Year != 2004 || g.UpdatedAt != "2026-12-03T12:00:00Z" {
		t.Errorf("a catalog game = %+v", g)
	}
	if g := games["test-scanned-ps2"]; !g.InCatalog || g.Year != nil {
		t.Errorf("a scanned game = %+v", g)
	}
	if g := games["test-gamma-ps2"]; g.InCatalog || g.Region != nil || *g.Year != 2001 {
		t.Errorf("a library game released in no region the site knows = %+v", g)
	}

	codes := map[string]CodeRow{}
	for _, c := range p.Codes {
		if _, dup := codes[c.Code]; dup {
			t.Errorf("%s written twice", c.Code)
		}
		codes[c.Code] = c
	}
	str := func(s *string) string {
		if s == nil {
			return "<nil>"
		}
		return *s
	}
	for code, want := range map[string]struct{ game, source, region, serial, variant string }{
		// The catalog's code, with the serial and region the library knows.
		"2000000000015": {"test-alpha-ps2", SourceCatalog, "NTSC-U", "SLUS-00001", "black-label"},
		"2000000000022": {"test-alpha-ps2", SourceCatalog, "<nil>", "<nil>", "greatest-hits"},
		"2000000000046": {"test-beta-ps2", SourceScan, "<nil>", "<nil>", "<nil>"},
		"2000000000039": {"test-scanned-ps2", SourceScan, "<nil>", "<nil>", "<nil>"},
		// The library's codes, by the most trusted source that gave the box.
		"2000000000053": {"test-alpha-ps2", SourceVGCollect, "PAL", "SLES-00001", "<nil>"},
		"2000000000060": {"test-gamma-ps2", SourceMADB, "<nil>", "SLKA-00001", "<nil>"},
	} {
		c, ok := codes[code]
		if !ok {
			t.Errorf("%s not written", code)
			continue
		}
		var variant string
		if c.Variant == nil {
			variant = "<nil>"
		} else {
			variant = string(*c.Variant)
		}
		region := "<nil>"
		if c.Region != nil {
			region = string(*c.Region)
		}
		if c.GameID != want.game || c.Source != want.source || region != want.region || str(c.Serial) != want.serial || variant != want.variant || c.UpdatedAt == "" {
			t.Errorf("%s = %+v (region %s, serial %s, variant %s), want %+v", code, c, region, str(c.Serial), variant, want)
		}
	}
	if _, ok := codes["2000000000077"]; ok {
		t.Error("a code the database gives another game was taken")
	}
	if _, ok := codes["2000000000084"]; ok {
		t.Error("a code of a platform the catalog lacks was written")
	}
	if len(codes) != 6 {
		t.Errorf("%d codes, want 6", len(codes))
	}
	if p.Owned != 1 || p.Waiting != 1 {
		t.Errorf("owned %d, waiting %d; want 1 and 1", p.Owned, p.Waiting)
	}
	bySource := p.BySource()
	if bySource[SourceCatalog] != 2 || bySource[SourceScan] != 2 || bySource[SourceVGCollect] != 1 || bySource[SourceMADB] != 1 {
		t.Errorf("BySource = %v", bySource)
	}
	// Rows come in a fixed order, so a push is the same every time.
	if !slices.IsSortedFunc(p.Games, func(a, b GameRow) int { return compareStrings(a.ID, b.ID) }) ||
		!slices.IsSortedFunc(p.Codes, func(a, b CodeRow) int { return compareStrings(a.Code, b.Code) }) {
		t.Error("rows are not in order")
	}
}

func compareStrings(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// WithOwned hands the codes the database holds for catalog games back to
// them, so a rebuild matches by them and never gives them away.
func TestWithOwnedGivesTheCatalogItsDatabaseCodes(t *testing.T) {
	t.Parallel()
	_, merged, _ := rowsFixture()
	owned := map[string]string{
		"2000000000091": "test-beta-ps2",
		"2000000000015": "test-alpha-ps2", // already the YAML's
		"2000000000077": "test-other-ps2", // a game the catalog lacks
	}
	got := WithOwned(merged, owned)
	if len(got[1].Barcodes) != 2 || got[1].Barcodes[1].Code != "2000000000091" {
		t.Errorf("test-beta-ps2 barcodes = %+v", got[1].Barcodes)
	}
	if len(got[0].Barcodes) != 2 {
		t.Errorf("a code the YAML lists was added again: %+v", got[0].Barcodes)
	}
	if len(merged[1].Barcodes) != 1 {
		t.Error("WithOwned changed its input")
	}
}

func TestRedactHidesEveryCode(t *testing.T) {
	t.Parallel()
	in := `Get "https://x/rest/v1/library_codes?code=in.(2000000000015,000002000091)": Key (code)=(00000020010050010) exists; offset 1000, status 409`
	out := Redact(in)
	if regexp.MustCompile(`\d{8,}`).MatchString(out) {
		t.Errorf("Redact left a code: %s", out)
	}
	if want := "offset 1000, status 409"; !regexp.MustCompile(regexp.QuoteMeta(want)).MatchString(out) {
		t.Errorf("Redact took more than codes: %s", out)
	}
}

// Who is trusted with a code: the curated catalog, then the scan job, then a
// checked report, then the public sources alike.
func TestSourceRankOrdersWhoIsTrusted(t *testing.T) {
	t.Parallel()
	order := []string{SourceCatalog, SourceScan, SourceReport, SourceRedump}
	for i := 1; i < len(order); i++ {
		if SourceRank(order[i-1]) <= SourceRank(order[i]) {
			t.Errorf("%s does not outrank %s", order[i-1], order[i])
		}
	}
	for _, public := range []string{SourceVGCollect, SourceMADB, "something new"} {
		if SourceRank(public) != SourceRank(SourceRedump) {
			t.Errorf("%s ranks apart from the other public sources", public)
		}
	}
}

// A push re-reads the owned codes just before it writes the codes: a public
// source's row for a code a scan or a report took in the meantime is left
// out, while the push's own catalog and scan rows stay.
func TestWithoutOwnedDropsPublicRowsForOwnedCodes(t *testing.T) {
	t.Parallel()
	rows := []CodeRow{
		{Code: "0000003000016", GameID: "a-ps2", Source: SourceRedump},
		{Code: "0000003000023", GameID: "b-ps2", Source: SourceCatalog},
		{Code: "0000003000030", GameID: "c-ps2", Source: SourceScan},
		{Code: "0000003000047", GameID: "d-ps2", Source: SourceVGCollect},
		{Code: "0000003000054", GameID: "e-ps2", Source: SourceMADB},
	}
	owned := []CodeRow{
		{Code: "0000003000016", GameID: "z-ps2", Source: SourceScan},
		{Code: "0000003000023", GameID: "b-ps2", Source: SourceCatalog},
		{Code: "0000003000047", GameID: "d-ps2", Source: SourceReport},
	}
	kept, dropped := WithoutOwned(rows, owned)
	var codes []string
	for _, r := range kept {
		codes = append(codes, r.Code)
	}
	if strings.Join(codes, ",") != "0000003000023,0000003000030,0000003000054" || dropped != 2 {
		t.Errorf("kept %v, dropped %d", codes, dropped)
	}
}
