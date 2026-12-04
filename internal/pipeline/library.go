package pipeline

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"

	"github.com/rflpazini/retroheat/internal/catalog"
	"github.com/rflpazini/retroheat/internal/library"
	"github.com/rflpazini/retroheat/internal/mirror"
	"github.com/rflpazini/retroheat/internal/snapshot"
)

// LibraryReader reads games from the library's tables (library_games), the
// games the scanner names beyond the catalog. Only games: their barcodes
// never reach the pipeline, so nothing it writes can carry one.
type LibraryReader interface {
	LibraryGames(ctx context.Context, ids []string) ([]library.GameRow, error)
}

// withHeld adds the library games someone keeps or saved, which the catalog
// lacks, as shelf-only entries: priced weekly by the keyword query cmd/scans
// would build, and named in catalog.json. One person is enough, since this
// decides what is priced, not what is published.
//
// The shelves are seen through the count and the library. Without either,
// or when a read fails, the shelf-only games the last catalog.json carried
// beyond the catalog stand in: a run that cannot see the shelves (a laptop,
// the catalog-only rewrite) neither adds nor drops one.
func withHeld(ctx context.Context, games []catalog.Game, rows []mirror.ShelfCount, counted bool, lib LibraryReader, dataDir string, log *slog.Logger) []catalog.Game {
	taken := make(map[string]bool, len(games))
	for _, g := range games {
		taken[g.ID] = true
	}
	if !counted || lib == nil {
		return append(games, carriedLibraryGames(dataDir, taken, log)...)
	}
	var ids []string
	for _, r := range rows {
		if r.Owned+r.Saved > 0 && !taken[r.GameID] {
			ids = append(ids, r.GameID)
		}
	}
	if len(ids) == 0 {
		return games
	}
	slices.Sort(ids)
	found, err := lib.LibraryGames(ctx, ids)
	if err != nil {
		log.Error("library games not read; keeping the last published", slog.String("err", err.Error()))
		return append(games, carriedLibraryGames(dataDir, taken, log)...)
	}
	out := games
	for _, r := range found {
		region := catalog.RegionNTSCU
		if r.Region != nil {
			region = *r.Region
		}
		var year int
		if r.Year != nil {
			year = *r.Year
		}
		if g, ok := shelfOnly(r.ID, r.Title, r.Platform, region, year, taken); ok {
			out = append(slices.Clip(out), g)
			taken[g.ID] = true
		}
	}
	return out
}

// carriedLibraryGames are the shelf-only entries of the last catalog.json
// that the catalog does not have.
func carriedLibraryGames(dataDir string, taken map[string]bool, log *slog.Logger) []catalog.Game {
	data, err := os.ReadFile(filepath.Join(dataDir, "catalog.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	var prev snapshot.Catalog
	if err == nil {
		err = json.Unmarshal(data, &prev)
	}
	if err != nil {
		log.Error("previous catalog.json unreadable; no library game carried", slog.String("err", err.Error()))
		return nil
	}
	var out []catalog.Game
	for _, e := range prev.Games {
		if !e.ShelfOnly {
			continue
		}
		var year int
		if e.Info != nil {
			year = e.Info.Year
		}
		if g, ok := shelfOnly(e.ID, e.Title, e.Platform, e.Region, year, taken); ok {
			out = append(out, g)
			taken[g.ID] = true
		}
	}
	return out
}

// shelfOnly is a library game as a catalog entry, when it can be one: a
// platform the catalog has, an id not taken, and whatever else the catalog
// asks of an entry.
func shelfOnly(id, title string, p catalog.Platform, region catalog.Region, year int, taken map[string]bool) (catalog.Game, bool) {
	if taken[id] || !p.Valid() {
		return catalog.Game{}, false
	}
	g := catalog.Game{
		ID:        id,
		Title:     title,
		Platform:  p,
		Region:    region,
		Variant:   catalog.VariantNone,
		ShelfOnly: true,
		Ebay:      catalog.EbayHints{Query: title + " " + p.SearchWords()},
	}
	if year != 0 {
		g.Info = &catalog.Info{Year: year}
	}
	return g, catalog.Validate([]catalog.Game{g}) == nil
}
