package main

import (
	"context"
	"testing"

	"github.com/rflpazini/retroheat/internal/catalog"
	"github.com/rflpazini/retroheat/internal/library"
)

// fakeCodes is the library's tables as saveCodes reads and writes them.
type fakeCodes struct {
	rows    map[string]library.CodeRow
	written []library.CodeRow
}

func (f *fakeCodes) LookupCodes(_ context.Context, codes []string) ([]library.CodeRow, error) {
	var out []library.CodeRow
	for _, c := range codes {
		if r, ok := f.rows[c]; ok {
			out = append(out, r)
		}
	}
	return out, nil
}

func (f *fakeCodes) UpsertLibraryGames(context.Context, []library.GameRow) error { return nil }

func (f *fakeCodes) UpsertLibraryCodes(_ context.Context, rows []library.CodeRow) error {
	f.written = append(f.written, rows...)
	return nil
}

func (f *fakeCodes) DeleteLibraryCodes(context.Context, []string, ...string) error { return nil }

// At the moment of writing, a row never overwrites a row of a higher source
// for another game, nor lowers the source of the same game's row: whatever
// the reads before it said, the database may have changed since.
func TestSaveCodesNeverOverwritesOrDowngradesAHigherRow(t *testing.T) {
	t.Parallel()
	sh2 := catalog.Game{ID: "silent-hill-2-ps2", Title: "Silent Hill 2", Platform: catalog.PS2, Variant: catalog.VariantNone}
	db := &fakeCodes{rows: map[string]library.CodeRow{
		"2000000000015": {Code: "2000000000015", GameID: "okage-shadow-king-ps2", Source: library.SourceScan},
		"2000000000022": {Code: "2000000000022", GameID: "silent-hill-2-ps2", Source: library.SourceScan},
		"2000000000039": {Code: "2000000000039", GameID: "okage-shadow-king-ps2", Source: library.SourceRedump},
		"2000000000046": {Code: "2000000000046", GameID: "god-hand-ps2", Source: library.SourceCatalog},
	}}
	codes := map[string][]catalog.Barcode{sh2.ID: {{Code: "2000000000015"}, {Code: "2000000000022"}, {Code: "2000000000039"}, {Code: "2000000000046"}, {Code: "2000000000053"}}}
	stored, _, err := saveCodes(context.Background(), db, []catalog.Game{sh2}, nil, codes, library.SourceReport, "2026-12-03T00:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]library.CodeRow{}
	for _, r := range db.written {
		got[r.Code] = r
	}
	for _, code := range []string{"2000000000015", "2000000000046"} {
		if r, ok := got[code]; ok {
			t.Errorf("%s overwrote a higher row of another game: %+v", code, r)
		}
	}
	if r := got["2000000000022"]; r.GameID != sh2.ID || r.Source != library.SourceScan {
		t.Errorf("the scan's row of the same game = %+v, want its source kept", r)
	}
	if r := got["2000000000039"]; r.GameID != sh2.ID || r.Source != library.SourceReport {
		t.Errorf("the public row = %+v, want the report's", r)
	}
	if stored != 3 || len(db.written) != 3 {
		t.Errorf("stored %d, wrote %d; want 3 (the two refused rows are not stored)", stored, len(db.written))
	}
}
