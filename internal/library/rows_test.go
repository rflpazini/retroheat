package library

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/rflpazini/retroheat/internal/catalog"
)

// The codes here are made up (20…: shops' own numbering, never on a box).
// The catalog's games carry none: those are the database's.
func rowsFixture() (games []catalog.Game, res Result) {
	games = []catalog.Game{
		{ID: "test-alpha-ps2", Title: "Test Alpha", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Variant: catalog.VariantBlackLabel, Info: &catalog.Info{Year: 2004}},
		{ID: "test-beta-ps2", Title: "Test Beta", Platform: catalog.PS2, Region: catalog.RegionPAL, Variant: catalog.VariantNone},
		// A game the scan job added.
		{ID: "test-scanned-ps2", Title: "Test Scanned", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Variant: catalog.VariantNone, ShelfOnly: true},
	}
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
	return games, res
}

func TestRowsWriteEveryGameAndEachCodeOnceByWhoSaidSo(t *testing.T) {
	t.Parallel()
	games, res := rowsFixture()
	// The database has Test Alpha's code from the catalog, and gives another
	// game a code by a scan.
	owned := map[string]string{"2000000000015": "test-alpha-ps2", "2000000000077": "test-other-ps2"}
	p := Rows(games, res, owned, "2026-12-03T12:00:00Z")

	byID := map[string]GameRow{}
	for _, g := range p.Games {
		byID[g.ID] = g
	}
	ids := slices.Sorted(func(yield func(string) bool) {
		for id := range byID {
			if !yield(id) {
				return
			}
		}
	})
	if want := []string{"test-alpha-ps2", "test-beta-ps2", "test-delta-ps2", "test-gamma-ps2", "test-scanned-ps2"}; !slices.Equal(ids, want) {
		t.Fatalf("games = %v, want %v", ids, want)
	}
	if g := byID["test-alpha-ps2"]; !g.InCatalog || g.Title != "Test Alpha" || *g.Region != catalog.RegionNTSCU || *g.Year != 2004 || g.UpdatedAt != "2026-12-03T12:00:00Z" {
		t.Errorf("a catalog game = %+v", g)
	}
	if g := byID["test-scanned-ps2"]; !g.InCatalog || g.Year != nil {
		t.Errorf("a scanned game = %+v", g)
	}
	if g := byID["test-gamma-ps2"]; g.InCatalog || g.Region != nil || *g.Year != 2001 {
		t.Errorf("a library game released in no region the site knows = %+v", g)
	}

	codes := map[string]CodeRow{}
	for _, c := range p.Codes {
		if _, dup := codes[c.Code]; dup {
			t.Errorf("%s written twice", c.Code)
		}
		if c.Source == SourceCatalog || c.Source == SourceScan || c.Source == SourceReport {
			t.Errorf("%s written as the %s's: those are the database's own", c.Code, c.Source)
		}
		codes[c.Code] = c
	}
	str := func(s *string) string {
		if s == nil {
			return "<nil>"
		}
		return *s
	}
	// The library's codes, by the most trusted source that gave the box.
	for code, want := range map[string]struct{ game, source, region, serial string }{
		"2000000000053": {"test-alpha-ps2", SourceVGCollect, "PAL", "SLES-00001"},
		"2000000000060": {"test-gamma-ps2", SourceMADB, "<nil>", "SLKA-00001"},
	} {
		c, ok := codes[code]
		if !ok {
			t.Errorf("%s not written", code)
			continue
		}
		region := "<nil>"
		if c.Region != nil {
			region = string(*c.Region)
		}
		if c.GameID != want.game || c.Source != want.source || region != want.region || str(c.Serial) != want.serial || c.Variant != nil || c.UpdatedAt == "" {
			t.Errorf("%s = %+v (region %s, serial %s), want %+v", code, c, region, str(c.Serial), want)
		}
	}
	if len(codes) != 2 {
		t.Errorf("%d codes, want 2: %v", len(codes), codes)
	}
	if p.Owned != 2 || p.Waiting != 1 {
		t.Errorf("owned %d, waiting %d; want 2 and 1", p.Owned, p.Waiting)
	}
	if bySource := p.BySource(); bySource[SourceVGCollect] != 1 || bySource[SourceMADB] != 1 || len(bySource) != 2 {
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

// WithCodes hands the codes the database holds for catalog games back to
// them, each with its own edition, so a build matches by them and a harvest
// knows what an entry has; a code the entry lists already, or of a game the
// catalog lacks, is left out.
func TestWithCodesGivesTheCatalogItsDatabaseCodes(t *testing.T) {
	t.Parallel()
	merged, _ := rowsFixture()
	merged[0].Barcodes = []catalog.Barcode{{Code: "2000000000015"}, {Code: "2000000000022", Variant: catalog.VariantGreatestHits}}
	merged[1].Barcodes = []catalog.Barcode{{Code: "2000000000046"}}
	gh, bl := catalog.VariantGreatestHits, catalog.VariantBlackLabel
	rows := []CodeRow{
		{Code: "2000000000091", GameID: "test-beta-ps2", Variant: &gh, Source: SourceReport},
		{Code: "2000000000015", GameID: "test-alpha-ps2", Variant: &bl, Source: SourceCatalog}, // already listed
		{Code: "2000000000077", GameID: "test-other-ps2", Source: SourceScan},                  // a game the catalog lacks
		{Code: "2000000000084", GameID: "test-alpha-ps2", Variant: &bl, Source: SourceCatalog}, // the entry's own edition
	}
	got := WithCodes(merged, rows)
	if want := []catalog.Barcode{{Code: "2000000000046"}, {Code: "2000000000091", Variant: gh}}; !slices.Equal(got[1].Barcodes, want) {
		t.Errorf("test-beta-ps2 barcodes = %+v, want %+v", got[1].Barcodes, want)
	}
	if want := []catalog.Barcode{{Code: "2000000000015"}, {Code: "2000000000022", Variant: gh}, {Code: "2000000000084"}}; !slices.Equal(got[0].Barcodes, want) {
		t.Errorf("test-alpha-ps2 barcodes = %+v, want %+v", got[0].Barcodes, want)
	}
	if len(merged[1].Barcodes) != 1 {
		t.Error("WithCodes changed its input")
	}
}

// CodeRowOf is a catalog code's row: the 13-digit form, and the edition
// printed on the box (the entry's own unless the code names another); and
// WithCodes reads it back as the same code.
func TestCodeRowOfRoundTripsThroughWithCodes(t *testing.T) {
	t.Parallel()
	g := catalog.Game{ID: "test-alpha-ps2", Variant: catalog.VariantBlackLabel}
	row, ok := CodeRowOf(g, catalog.Barcode{Code: "000000000017"}, SourceCatalog, "2026-12-03T12:00:00Z")
	if !ok || row.Code != "0000000000017" || row.GameID != g.ID || row.Variant == nil || *row.Variant != catalog.VariantBlackLabel || row.Source != SourceCatalog {
		t.Errorf("row = %+v, %v", row, ok)
	}
	back := WithCodes([]catalog.Game{g}, []CodeRow{row})
	if want := []catalog.Barcode{{Code: "0000000000017"}}; !slices.Equal(back[0].Barcodes, want) {
		t.Errorf("read back as %+v", back[0].Barcodes)
	}
	if _, ok := CodeRowOf(g, catalog.Barcode{Code: "12345"}, SourceCatalog, ""); ok {
		t.Error("a malformed code made a row")
	}
	plain := catalog.Game{ID: "test-beta-ps2", Variant: catalog.VariantNone}
	if row, _ := CodeRowOf(plain, catalog.Barcode{Code: "2000000000015"}, SourceReport, ""); row.Variant != nil {
		t.Errorf("a plain entry's code has variant %v", *row.Variant)
	}
}

// Whatever goes through a Redacting writer comes out without a code, and
// the writer reports every byte taken, as fmt expects.
func TestRedactingHidesEveryCodeWritten(t *testing.T) {
	t.Parallel()
	var out strings.Builder
	w := Redacting(&out)
	n, err := fmt.Fprintf(w, "silent-hill-2-ps2: dropped %s (%s)\n", "2000000000015", "is a PAL box")
	if err != nil || n != len("silent-hill-2-ps2: dropped 2000000000015 (is a PAL box)\n") {
		t.Errorf("wrote %d, %v", n, err)
	}
	if got := out.String(); got != "silent-hill-2-ps2: dropped <code> (is a PAL box)\n" {
		t.Errorf("wrote %q", got)
	}
}

func TestRedactHidesEveryCode(t *testing.T) {
	t.Parallel()
	in := `Get "https://x/rest/v1/library_codes?code=in.(2000000000015,200000000001)": Key (code)=(00000020010050010) exists; offset 1000, status 409`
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
