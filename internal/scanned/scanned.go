// Package scanned keeps what the scheduled job learned from barcodes people
// scanned and the catalog did not know: which game each code is, and the
// games that were not in the catalog at all. It lives in data/scanned.json,
// next to the prices, because the job writes it and commits it; the curated
// catalog under catalog/ stays the part a person reviews.
//
// Every code is looked up once. A phone scanning the same box later reads
// the answer from the site's own files, never from eBay.
package scanned

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/rflpazini/retroheat/internal/catalog"
)

const (
	// FileName is the store's name inside the data directory.
	FileName = "scanned.json"
	// Schema changes when the file's shape does.
	Schema = 1
)

// Status is what became of a code.
type Status string

const (
	// Matched: the code is a box of a game the catalog already had.
	Matched Status = "matched"
	// Added: the code's game was not in the catalog, and the job added it here.
	Added Status = "added"
	// Unresolved: eBay could not place the code; asked again after a while.
	Unresolved Status = "unresolved"
)

// Code is the answer for one barcode, keyed by its 13-digit form.
type Code struct {
	Status Status `json:"status"`
	// GameID is the game the code belongs to, for Matched and Added.
	GameID string `json:"game_id,omitempty"`
	// Variant is the edition printed on this box, when not the game's own.
	Variant catalog.Variant `json:"variant,omitempty"`
	EPID    string          `json:"epid,omitempty"`
	// Product is eBay's product title, kept so a person can audit the match,
	// and so an Unresolved code on an untracked platform still says what it is.
	Product string `json:"product,omitempty"`
	Reason  string `json:"reason,omitempty"`
	// Checked is the day eBay was asked, YYYY-MM-DD.
	Checked string `json:"checked"`
}

// Game is a game the catalog did not have, found through one of its codes.
// It joins the catalog as shelf-only: priced weekly by that code, never on a
// trending board.
type Game struct {
	ID       string           `json:"id"`
	Title    string           `json:"title"`
	Platform catalog.Platform `json:"platform"`
	Region   catalog.Region   `json:"region"`
	Variant  catalog.Variant  `json:"variant"`
	Year     int              `json:"year,omitempty"`
	// Query is the keyword search, used when the code alone finds too few listings.
	Query string `json:"query"`
	// GTIN is the code the game is priced by.
	GTIN string `json:"gtin"`
}

type File struct {
	Schema int             `json:"schema"`
	AsOf   string          `json:"as_of"`
	Codes  map[string]Code `json:"codes"`
	Games  []Game          `json:"games"`
}

// Empty is the store before anything was scanned.
func Empty() File { return File{Schema: Schema, Codes: map[string]Code{}} }

// Read loads the store, or an empty one when there is none yet. A file of
// another schema is an error: misreading it could re-ask eBay about every
// code or drop games the site already shows.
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
	if f.Schema != Schema {
		return File{}, fmt.Errorf("%s: schema %d, this build reads %d", FileName, f.Schema, Schema)
	}
	if f.Codes == nil {
		f.Codes = map[string]Code{}
	}
	return f, nil
}

// Write stores the file deterministically: games by id, codes by key (the
// encoder orders map keys), so an unchanged store writes the same bytes.
func Write(dataDir string, f File) error {
	f.Schema = Schema
	if f.Codes == nil {
		f.Codes = map[string]Code{}
	}
	f.Games = slices.Clone(f.Games)
	slices.SortFunc(f.Games, func(a, b Game) int { return strings.Compare(a.ID, b.ID) })
	if f.Games == nil {
		f.Games = []Game{}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	if err := enc.Encode(f); err != nil {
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

// Due reports whether a code should be looked up: never asked, or asked and
// left unresolved at least retry ago. Matched and added codes are settled.
func (f File) Due(code string, now time.Time, retry time.Duration) bool {
	c, ok := f.Codes[code]
	if !ok {
		return true
	}
	if c.Status != Unresolved {
		return false
	}
	checked, err := time.Parse(time.DateOnly, c.Checked)
	if err != nil {
		return true
	}
	return now.UTC().Sub(checked) >= retry
}

// Merge adds the store to the curated catalog: its games as shelf-only
// entries priced by their code, and every matched or added code as a barcode
// of its game. The curated catalog wins every disagreement, so a person
// adding a game or a code by hand can never make the run fail: a scanned
// game whose id the catalog now has is dropped, and a code the catalog
// already lists is skipped.
func Merge(curated []catalog.Game, f File) []catalog.Game {
	out := slices.Clone(curated)
	index := map[string]int{}
	owned := map[string]bool{}
	for i, g := range out {
		index[g.ID] = i
		for _, bc := range g.Barcodes {
			if key, ok := catalog.NormalizeGTIN(bc.Code); ok {
				owned[key] = true
			}
		}
	}
	games := slices.Clone(f.Games)
	slices.SortFunc(games, func(a, b Game) int { return strings.Compare(a.ID, b.ID) })
	for _, s := range games {
		if _, taken := index[s.ID]; taken || !s.Platform.Valid() {
			continue
		}
		g := catalog.Game{
			ID:        s.ID,
			Title:     s.Title,
			Region:    s.Region,
			Variant:   s.Variant,
			Platform:  s.Platform,
			ShelfOnly: true,
			Ebay:      catalog.EbayHints{Query: s.Query, GTIN: s.GTIN},
		}
		if g.Region == "" {
			g.Region = catalog.RegionNTSCU
		}
		if g.Variant == "" {
			g.Variant = catalog.VariantNone
		}
		if s.Year != 0 {
			g.Info = &catalog.Info{Year: s.Year}
		}
		index[g.ID] = len(out)
		out = append(out, g)
	}
	keys := make([]string, 0, len(f.Codes))
	for k := range f.Codes {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, key := range keys {
		c := f.Codes[key]
		if c.Status == Unresolved || owned[key] {
			continue
		}
		i, ok := index[c.GameID]
		if !ok {
			continue
		}
		bc := catalog.Barcode{Code: key}
		if c.Variant != "" && c.Variant != catalog.VariantNone && c.Variant != out[i].Variant {
			bc.Variant = c.Variant
		}
		out[i].Barcodes = append(slices.Clone(out[i].Barcodes), bc)
		owned[key] = true
	}
	return out
}
