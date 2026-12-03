package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/rflpazini/retroheat/internal/catalog"
	"github.com/rflpazini/retroheat/internal/library"
	"github.com/rflpazini/retroheat/internal/provider"
	"github.com/rflpazini/retroheat/internal/provider/ebay"
	"github.com/rflpazini/retroheat/internal/scanned"
)

// resolver is the part of the eBay client the job uses, so the tests can
// answer for eBay without a server.
type resolver interface {
	ResolveCode(ctx context.Context, gtin string) (ebay.Resolution, error)
}

// callsPerCode is what one lookup can spend: the search by code and the read
// of its product.
const callsPerCode = 2

// queue turns the codes people asked about into the ones to look up now:
// valid, each once, in the order first asked, and neither already in the
// catalog nor settled in the store (an unresolved code waits retry).
func queue(asked []string, games []catalog.Game, store scanned.File, now time.Time, retry time.Duration) []string {
	known := map[string]bool{}
	for _, g := range games {
		for _, bc := range g.Barcodes {
			if key, ok := catalog.NormalizeGTIN(bc.Code); ok {
				known[key] = true
			}
		}
	}
	var out []string
	seen := map[string]bool{}
	for _, raw := range asked {
		key, ok := catalog.NormalizeGTIN(strings.TrimSpace(raw))
		if !ok || seen[key] || known[key] || !store.Due(key, now, retry) {
			continue
		}
		seen[key] = true
		out = append(out, key)
	}
	return out
}

// fromTheLibrary marks an outcome the library answered.
const fromTheLibrary = "library"

// outcome is what one lookup did to the store, for the run's summary.
type outcome struct {
	Code   string
	Status scanned.Status
	GameID string
	Note   string
}

// apply records eBay's answer for a code. A product that is a game the
// catalog has (judged the way the barcode harvest judges products) becomes a
// matched code; a game only the library has (held: its games on the
// product's platform) is found as that game, the way the library finds a
// title; any other game is added as a shelf-only game priced by the code,
// under an id no game holds; a product matching several games is left
// unresolved rather than guessed, with the candidates named for a person.
func apply(store *scanned.File, games []catalog.Game, held []library.GameRow, res ebay.Resolution, today string) outcome {
	product := ebay.Product{Title: res.ProductTitle, GTINs: []string{res.Code}}
	var candidates []catalog.Game
	var variants []catalog.Variant
	for _, g := range games {
		if g.Platform != res.Platform {
			continue
		}
		if v, _, ok := ebay.Judge(g, product); ok {
			candidates = append(candidates, g)
			variants = append(variants, v)
		}
	}
	pick := -1
	for i, g := range candidates {
		if fold(g.Title) == fold(res.Name) {
			pick = i
			break
		}
	}
	if pick < 0 && len(candidates) == 1 {
		pick = 0
	}
	if pick < 0 && len(candidates) > 1 {
		ids := make([]string, len(candidates))
		for i, g := range candidates {
			ids[i] = g.ID
		}
		why := "matches several catalog games: " + strings.Join(ids, ", ")
		store.Codes[res.Code] = scanned.Code{Status: scanned.Unresolved, Reason: why, EPID: res.EPID, Product: res.ProductTitle, Checked: today}
		return outcome{Code: res.Code, Status: scanned.Unresolved, Note: why}
	}
	if pick >= 0 {
		g := candidates[pick]
		c := scanned.Code{Status: scanned.Matched, GameID: g.ID, EPID: res.EPID, Product: res.ProductTitle, Checked: today}
		if v := variants[pick]; v != catalog.VariantNone && v != g.Variant {
			c.Variant = v
		}
		store.Codes[res.Code] = c
		return outcome{Code: res.Code, Status: scanned.Matched, GameID: g.ID}
	}

	taken := map[string]bool{}
	for _, g := range games {
		taken[g.ID] = true
	}
	for _, g := range store.Games {
		taken[g.ID] = true
	}
	key := library.GameKey(res.Platform, res.Name)
	var same []string
	for _, g := range held {
		if !taken[g.ID] && library.GameKey(g.Platform, g.Title) == key {
			same = append(same, g.ID)
		}
	}
	switch {
	case len(same) == 1:
		// The answer is the database's alone, like the library's own.
		return outcome{Code: res.Code, Status: scanned.Added, GameID: same[0]}
	case len(same) > 1:
		why := "matches several library games: " + strings.Join(same, ", ")
		store.Codes[res.Code] = scanned.Code{Status: scanned.Unresolved, Reason: why, EPID: res.EPID, Product: res.ProductTitle, Checked: today}
		return outcome{Code: res.Code, Status: scanned.Unresolved, Note: why}
	}
	for _, g := range held {
		taken[g.ID] = true
	}
	id := newID(res, taken)
	store.Games = append(store.Games, scanned.Game{
		ID:       id,
		Title:    res.Name,
		Platform: res.Platform,
		Region:   res.Region,
		Variant:  res.Variant,
		Year:     res.Year,
		Query:    res.Name + " " + res.Platform.SearchWords(),
		GTIN:     res.Code,
	})
	store.Codes[res.Code] = scanned.Code{Status: scanned.Added, GameID: id, EPID: res.EPID, Product: res.ProductTitle, Checked: today}
	return outcome{Code: res.Code, Status: scanned.Added, GameID: id}
}

// newID is the catalog's slug for a scanned game: its name and platform, the
// region before the platform when the plain one is taken, then a number.
func newID(res ebay.Resolution, taken map[string]bool) string {
	base := slug(res.Name)
	try := []string{base + "-" + string(res.Platform)}
	if res.Region != catalog.RegionNTSCU && res.Region != "" {
		try = append(try, base+"-"+slug(string(res.Region))+"-"+string(res.Platform))
	}
	for _, id := range try {
		if !taken[id] {
			return id
		}
	}
	for n := 2; ; n++ {
		id := fmt.Sprintf("%s-%d-%s", base, n, res.Platform)
		if !taken[id] {
			return id
		}
	}
}

// slug is the catalog's id rule for a title (library.Slug), with a
// placeholder for a title that has no Latin letters to write one from.
func slug(s string) string {
	if out := library.Slug(s); out != "" {
		return out
	}
	return "game"
}

func fold(s string) string { return slug(s) }

// libraryGames reads the library's games on a platform; nil without a
// database, where there are none to find or to keep clear of.
type libraryGames func(ctx context.Context, p catalog.Platform) ([]library.GameRow, error)

// lookup asks eBay about queued codes until the budget or the queue runs
// out. A rate-limited eBay stops the run; a code eBay could not answer for
// stays queued for the next one. Unresolved answers are recorded like any
// other. The library's games on a product's platform are read once, the
// first time eBay names a product there; a failed read stops the run, the
// code staying queued, since an id minted without them could be one a
// library game holds.
func lookup(ctx context.Context, src resolver, read libraryGames, store *scanned.File, games []catalog.Game, codes []string, budget int, today string) ([]outcome, int, error) {
	held := map[catalog.Platform][]library.GameRow{}
	heldOn := func(p catalog.Platform) ([]library.GameRow, error) {
		if rows, ok := held[p]; ok || read == nil {
			return rows, nil
		}
		rows, err := read(ctx, p)
		if err != nil {
			return nil, err
		}
		held[p] = rows
		return rows, nil
	}
	var done []outcome
	spent := 0
	for i, code := range codes {
		if spent+callsPerCode > budget {
			return done, len(codes) - i, nil
		}
		spent += callsPerCode
		res, err := src.ResolveCode(ctx, code)
		var u *ebay.Unresolved
		switch {
		case errors.As(err, &u):
			store.Codes[code] = scanned.Code{Status: scanned.Unresolved, Reason: u.Reason, Product: u.ProductTitle, Checked: today}
			done = append(done, outcome{Code: code, Status: scanned.Unresolved, Note: u.Reason})
		case errors.Is(err, provider.ErrRateLimited) || ctx.Err() != nil:
			return done, len(codes) - i, cmpErr(ctx.Err(), err)
		case err != nil:
			done = append(done, outcome{Code: code, Note: "eBay did not answer (" + err.Error() + "); asked again next run"})
		default:
			lib, err := heldOn(res.Platform)
			if err != nil {
				return done, len(codes) - i, err
			}
			done = append(done, apply(store, mergedGames(games, *store), lib, res, today))
		}
	}
	return done, 0, nil
}

// mergedGames is the catalog as the site will serve it, so a code looked up
// after another in the same run can match the game that one just added.
func mergedGames(curated []catalog.Game, store scanned.File) []catalog.Game {
	return scanned.Merge(curated, store)
}

func cmpErr(a, b error) error {
	if a != nil {
		return a
	}
	return b
}

// summary counts what the run did. It names no code: the job's output is
// public, and barcodes live only in the database.
func summary(done []outcome, waiting int) []string {
	counts := map[scanned.Status]int{}
	inLibrary := 0
	for _, o := range done {
		counts[o.Status]++
		if o.Note == fromTheLibrary {
			inLibrary++
		}
	}
	free := ""
	if inLibrary > 0 {
		free = fmt.Sprintf(" (%d in the library, no call)", inLibrary)
	}
	lines := []string{fmt.Sprintf("looked up %d%s: %d matched, %d added, %d unresolved; %d still queued",
		len(done), free, counts[scanned.Matched], counts[scanned.Added], counts[scanned.Unresolved], waiting)}
	if n := counts[""]; n > 0 {
		lines = append(lines, fmt.Sprintf("%d codes eBay did not answer; asked again next run", n))
	}
	return lines
}

// fromDatabase settles the codes the library knows, at no call: a box of a
// game the catalog (or the scan job) has is matched to it, and one of a game
// only the library has is found as that game. Neither is written to
// scanned.json, which the site publishes: the answer is already in the
// database. The rest go on to eBay, in order.
func fromDatabase(hits []library.CodeRow, games []catalog.Game, codes []string) (done []outcome, rest []string) {
	known := make(map[string]string, len(hits))
	for _, h := range hits {
		known[h.Code] = h.GameID
	}
	tracked := make(map[string]bool, len(games))
	for _, g := range games {
		tracked[g.ID] = true
	}
	for _, code := range codes {
		id, ok := known[code]
		if !ok {
			rest = append(rest, code)
			continue
		}
		status := scanned.Added
		if tracked[id] {
			status = scanned.Matched
		}
		done = append(done, outcome{Code: code, Status: status, GameID: id, Note: fromTheLibrary})
	}
	return done, rest
}

// toDatabase is what eBay taught, as the library's rows: each game a placed
// code names (games is the catalog with the scan job's games), then the code,
// from a scan. A code placed on a game only the library has is written
// alone: that game's row is the library's.
func toDatabase(looked []outcome, games []catalog.Game, store scanned.File, now string) ([]library.GameRow, []library.CodeRow) {
	byID := make(map[string]catalog.Game, len(games))
	for _, g := range games {
		byID[g.ID] = g
	}
	var gameRows []library.GameRow
	var codeRows []library.CodeRow
	written := map[string]bool{}
	for _, o := range looked {
		g, ok := byID[o.GameID]
		if !ok && o.Status == scanned.Added {
			codeRows = append(codeRows, library.CodeRow{Code: o.Code, GameID: o.GameID, Source: library.SourceScan, UpdatedAt: now})
			continue
		}
		if (o.Status != scanned.Matched && o.Status != scanned.Added) || !ok {
			continue
		}
		if !written[g.ID] {
			gameRows = append(gameRows, library.CatalogRow(g, now))
			written[g.ID] = true
		}
		row := library.CodeRow{Code: o.Code, GameID: g.ID, Source: library.SourceScan, UpdatedAt: now}
		if v := store.Codes[o.Code].Variant; v != "" && v != catalog.VariantNone {
			row.Variant = &v
		}
		codeRows = append(codeRows, row)
	}
	return gameRows, codeRows
}
