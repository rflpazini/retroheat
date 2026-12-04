// Package scanned keeps the games the scheduled job found through barcodes
// people scanned and the catalog did not have. It lives in data/scanned.json,
// next to the prices, because the job writes it and commits it; the curated
// catalog under catalog/ stays the part a person reviews.
//
// It names no barcode: the site publishes the file, and barcodes live only
// in the database. Which game each code is, and the codes eBay could not
// place, are kept in the library's tables (library_codes, barcode_misses).
package scanned

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/rflpazini/retroheat/internal/catalog"
)

const (
	// FileName is the store's name inside the data directory.
	FileName = "scanned.json"
	// Schema changes when the file's shape does.
	Schema = 2
	// listedCodes is the schema that listed every code looked up and priced
	// its games by one. It is still read, without them.
	listedCodes = 1
)

// Game is a game the catalog did not have, found through a scanned code. It
// joins the catalog as shelf-only: priced weekly by its keyword search,
// never on a trending board.
type Game struct {
	ID       string           `json:"id"`
	Title    string           `json:"title"`
	Platform catalog.Platform `json:"platform"`
	Region   catalog.Region   `json:"region"`
	Variant  catalog.Variant  `json:"variant"`
	Year     int              `json:"year,omitempty"`
	// Query is the keyword search the game is priced by.
	Query string `json:"query"`
}

type File struct {
	Schema int    `json:"schema"`
	AsOf   string `json:"as_of"`
	Games  []Game `json:"games"`
}

// Empty is the store before anything was scanned.
func Empty() File { return File{Schema: Schema} }

// Read loads the store, or an empty one when there is none yet. A file of
// another schema is an error, since misreading it could drop games the site
// already shows; one that still lists codes is read without them.
func Read(dataDir string) (File, error) {
	data, err := os.ReadFile(filepath.Join(dataDir, FileName))
	if errors.Is(err, os.ErrNotExist) {
		return Empty(), nil
	}
	if err != nil {
		return File{}, fmt.Errorf("read %s: %w", FileName, err)
	}
	var f File
	if err := json.Unmarshal(data, &f); err != nil {
		return File{}, fmt.Errorf("parse %s: %w", FileName, err)
	}
	if f.Schema != Schema && f.Schema != listedCodes {
		return File{}, fmt.Errorf("%s: schema %d, this build reads %d", FileName, f.Schema, Schema)
	}
	f.Schema = Schema
	return f, nil
}

// Write stores the file deterministically: games by id, codes by key (the
// encoder orders map keys), so an unchanged store writes the same bytes.
func Write(dataDir string, f File) error {
	f.Schema = Schema
	f.Games = slices.Clone(f.Games)
	slices.SortFunc(f.Games, func(a, b Game) int { return strings.Compare(a.ID, b.ID) })
	if f.Games == nil {
		f.Games = []Game{}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	// codes stays, always empty, for a site built when the file listed them.
	onDisk := struct {
		Schema int            `json:"schema"`
		AsOf   string         `json:"as_of"`
		Codes  map[string]any `json:"codes"`
		Games  []Game         `json:"games"`
	}{f.Schema, f.AsOf, map[string]any{}, f.Games}
	if err := enc.Encode(onDisk); err != nil {
		return err
	}
	path := filepath.Join(dataDir, FileName)
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Merge adds the store's games to the curated catalog as shelf-only
// entries. The curated catalog wins: a scanned game whose id it now has is
// dropped, so a person adding the game by hand can never make the run fail.
// A game of a platform the catalog does not serve waits.
func Merge(curated []catalog.Game, f File) []catalog.Game {
	out := slices.Clone(curated)
	taken := map[string]bool{}
	for _, g := range out {
		taken[g.ID] = true
	}
	games := slices.Clone(f.Games)
	slices.SortFunc(games, func(a, b Game) int { return strings.Compare(a.ID, b.ID) })
	for _, s := range games {
		if taken[s.ID] || !s.Platform.Valid() {
			continue
		}
		g := catalog.Game{
			ID:        s.ID,
			Title:     s.Title,
			Region:    cmp.Or(s.Region, catalog.RegionNTSCU),
			Variant:   cmp.Or(s.Variant, catalog.VariantNone),
			Platform:  s.Platform,
			ShelfOnly: true,
			Ebay:      catalog.EbayHints{Query: s.Query},
		}
		if s.Year != 0 {
			g.Info = &catalog.Info{Year: s.Year}
		}
		taken[g.ID] = true
		out = append(out, g)
	}
	return out
}
