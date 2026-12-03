package main

import (
	"context"
	"slices"

	"github.com/rflpazini/retroheat/internal/catalog"
	"github.com/rflpazini/retroheat/internal/library"
)

// curatedSources are the codes this command looks after in library_codes:
// the ones it harvested for the catalog, and the pairings people made that
// it checked. The rest (scans, the public sources) are other commands'.
var curatedSources = []string{library.SourceCatalog, library.SourceReport}

// codeWriter is the part of the database a save reads and writes.
type codeWriter interface {
	LookupCodes(ctx context.Context, codes []string) ([]library.CodeRow, error)
	UpsertLibraryGames(ctx context.Context, rows []library.GameRow) error
	UpsertLibraryCodes(ctx context.Context, rows []library.CodeRow) error
	DeleteLibraryCodes(ctx context.Context, codes []string, sources ...string) error
}

// saveCodes makes the database's codes for each entry in codes exactly the
// ones listed there: the entry's game row first (a code must name a game the
// table has), then its codes, then a delete of the ones it had and no longer
// lists. A code the database already gives the same game keeps the region
// and serial of the box it is on, whoever recorded it, and its source when
// that is the catalog's or a report's; otherwise the code is source's. had
// is what the database held of curatedSources. It returns how many codes
// were stored and removed.
func saveCodes(ctx context.Context, db codeWriter, games []catalog.Game, had []library.CodeRow, codes map[string][]catalog.Barcode, source, now string) (stored, removed int, err error) {
	byID := make(map[string]catalog.Game, len(games))
	for _, g := range games {
		byID[g.ID] = g
	}
	ids := make([]string, 0, len(codes))
	for id := range codes {
		ids = append(ids, id)
	}
	slices.Sort(ids)

	var gameRows []library.GameRow
	var codeRows []library.CodeRow
	var gone []string
	for _, id := range ids {
		g, ok := byID[id]
		if !ok {
			continue
		}
		gameRows = append(gameRows, library.CatalogRow(g, now))
		keep := map[string]bool{}
		for _, bc := range codes[id] {
			row, ok := library.CodeRowOf(g, bc, source, now)
			if !ok || keep[row.Code] {
				continue
			}
			keep[row.Code] = true
			codeRows = append(codeRows, row)
		}
		for _, r := range had {
			if r.GameID == id && !keep[r.Code] {
				gone = append(gone, r.Code)
			}
		}
	}
	codeRows, err = keepBoxes(ctx, db, codeRows)
	if err != nil {
		return 0, 0, err
	}
	if err := db.UpsertLibraryGames(ctx, gameRows); err != nil {
		return 0, 0, err
	}
	if err := db.UpsertLibraryCodes(ctx, codeRows); err != nil {
		return 0, 0, err
	}
	slices.Sort(gone)
	if err := db.DeleteLibraryCodes(ctx, gone, curatedSources...); err != nil {
		return len(codeRows), 0, err
	}
	return len(codeRows), len(gone), nil
}

// keepBoxes reads what the database records of each row's code, just before
// the write, and settles the row against it by library.SourceRank: a row
// never overwrites a higher source's row of another game, and is left out;
// the same game's row keeps the region and serial of its box (an upsert
// writes every column, and would otherwise blank them) and its source, when
// that ranks higher or is the catalog's or a report's. A row over a lower
// source's code of another game takes it.
func keepBoxes(ctx context.Context, db codeWriter, rows []library.CodeRow) ([]library.CodeRow, error) {
	codes := make([]string, len(rows))
	for i, r := range rows {
		codes[i] = r.Code
	}
	known, err := db.LookupCodes(ctx, codes)
	if err != nil {
		return nil, err
	}
	byCode := make(map[string]library.CodeRow, len(known))
	for _, k := range known {
		byCode[k.Code] = k
	}
	out := make([]library.CodeRow, 0, len(rows))
	for _, r := range rows {
		k, ok := byCode[r.Code]
		higher := ok && library.SourceRank(k.Source) > library.SourceRank(r.Source)
		switch {
		case !ok:
		case k.GameID != r.GameID:
			if higher {
				continue
			}
		default:
			r.Region, r.Serial = k.Region, k.Serial
			if higher || slices.Contains(curatedSources, k.Source) {
				r.Source = k.Source
			}
		}
		out = append(out, r)
	}
	return out, nil
}
