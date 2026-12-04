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

// queue turns the codes people asked about into the ones to look up: valid,
// each once, in the order first asked. Which of them are settled is the
// database's to say.
func queue(asked []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, raw := range asked {
		key, ok := catalog.NormalizeGTIN(strings.TrimSpace(raw))
		if !ok || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, key)
	}
	return out
}

// due drops the codes eBay could not place less than retry ago, and those it
// did not answer for less than noAnswerRetry ago. A miss whose day cannot be
// read is asked again rather than left forever.
func due(codes []string, misses []library.MissRow, now time.Time, retry time.Duration) []string {
	recent := map[string]bool{}
	for _, m := range misses {
		wait := retry
		if m.Reason != nil && *m.Reason == noAnswerReason {
			wait = noAnswerRetry
		}
		checked, err := time.Parse(time.DateOnly, m.Checked)
		recent[m.Code] = err == nil && now.UTC().Sub(checked) < wait
	}
	var out []string
	for _, c := range codes {
		if !recent[c] {
			out = append(out, c)
		}
	}
	return out
}

// fromTheLibrary marks an outcome the library answered.
const fromTheLibrary = "library"

// status is what became of a code.
type status string

const (
	// matched: the code is a box of a game the catalog already had.
	matched status = "matched"
	// added: the code's game was not in the catalog; the job added it.
	added status = "added"
	// unresolved: eBay could not place the code; asked again after a while.
	unresolved status = "unresolved"
	// noAnswer: eBay did not answer (an error that is not a rate limit);
	// asked again the next day, so a few such codes cannot hold the head of
	// the queue and starve the rest.
	noAnswer status = "no-answer"
)

// noAnswerReason is the reason a noAnswer miss is stored with, which due
// reads to ask again after noAnswerRetry rather than the usual wait.
const noAnswerReason = "eBay did not answer"

// noAnswerRetry is how long a code eBay did not answer for waits. A miss
// records its UTC day, so it is asked again the next day.
const noAnswerRetry = 24 * time.Hour

// outcome is what one lookup found, for the database and the run's summary.
// Every lookup has a status, noAnswer when eBay did not answer.
type outcome struct {
	Code   string
	Status status
	GameID string
	// Variant is the edition printed on a matched box, when not the game's own.
	Variant catalog.Variant
	Note    string
}

// apply reads eBay's answer for a code. A product that is a game the catalog
// has (judged the way the barcode harvest judges products) is a match; a
// game only the library has (held: its games on the product's platform) is
// found as that game, the way the library finds a title; any other game is
// added to the store as a shelf-only game priced by its title, under an id
// no game holds; a product matching several games is left unresolved rather
// than guessed, with the candidates named for a person.
func apply(store *scanned.File, games []catalog.Game, held []library.GameRow, res ebay.Resolution) outcome {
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
		return outcome{Code: res.Code, Status: unresolved, Note: "matches several catalog games: " + strings.Join(ids, ", ")}
	}
	if pick >= 0 {
		g := candidates[pick]
		o := outcome{Code: res.Code, Status: matched, GameID: g.ID}
		if v := variants[pick]; v != catalog.VariantNone && v != g.Variant {
			o.Variant = v
		}
		return o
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
		// The game's row is the library's: only the code is written.
		return outcome{Code: res.Code, Status: added, GameID: same[0]}
	case len(same) > 1:
		return outcome{Code: res.Code, Status: unresolved, Note: "matches several library games: " + strings.Join(same, ", ")}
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
	})
	return outcome{Code: res.Code, Status: added, GameID: id}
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

// libraryGames reads the library's games on a platform; nil reads none.
type libraryGames func(ctx context.Context, p catalog.Platform) ([]library.GameRow, error)

// lookup asks eBay about queued codes until the budget or the queue runs
// out. A rate-limited eBay stops the run, the rest staying queued; a code
// eBay did not answer for is a noAnswer, asked again the next day.
// Unresolved answers count like any other. The library's games on a
// product's platform are read once, the first time eBay names a product
// there; a failed read stops the run, the code staying queued, since an id
// minted without them could be one a library game holds.
func lookup(ctx context.Context, src resolver, read libraryGames, store *scanned.File, games []catalog.Game, codes []string, budget int) ([]outcome, int, error) {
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
			done = append(done, outcome{Code: code, Status: unresolved, Note: u.Reason})
		case errors.Is(err, provider.ErrRateLimited) || ctx.Err() != nil:
			return done, len(codes) - i, cmpErr(ctx.Err(), err)
		case err != nil:
			// The error is not kept: it quotes the request, code and all.
			done = append(done, outcome{Code: code, Status: noAnswer, Note: noAnswerReason})
		default:
			lib, err := heldOn(res.Platform)
			if err != nil {
				return done, len(codes) - i, err
			}
			done = append(done, apply(store, scanned.Merge(games, *store), lib, res))
		}
	}
	return done, 0, nil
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
	counts := map[status]int{}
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
		len(done), free, counts[matched], counts[added], counts[unresolved], waiting)}
	if n := counts[noAnswer]; n > 0 {
		lines = append(lines, fmt.Sprintf("%d codes eBay did not answer; asked again tomorrow", n))
	}
	return lines
}

// fromDatabase settles the codes the library knows, at no call: a box of a
// game the catalog (or the scan job) has is matched to it, and one of a game
// only the library has is found as that game. The answer is already in the
// database; the rest go on to eBay, in order.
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
		st := added
		if tracked[id] {
			st = matched
		}
		done = append(done, outcome{Code: code, Status: st, GameID: id, Note: fromTheLibrary})
	}
	return done, rest
}

// toDatabase is what eBay taught, as the library's rows: each game a placed
// code names (games is the catalog with the scan job's games) and the code,
// from a scan; and each code eBay could not place or did not answer for, as
// a miss of today. A code placed on a game only the library has is written
// alone: that game's row is the library's.
func toDatabase(looked []outcome, games []catalog.Game, now, today string) ([]library.GameRow, []library.CodeRow, []library.MissRow) {
	byID := make(map[string]catalog.Game, len(games))
	for _, g := range games {
		byID[g.ID] = g
	}
	var gameRows []library.GameRow
	var codeRows []library.CodeRow
	var missRows []library.MissRow
	written := map[string]bool{}
	for _, o := range looked {
		if o.Status == unresolved || o.Status == noAnswer {
			missRows = append(missRows, library.MissRow{Code: o.Code, Checked: today, Reason: &o.Note})
			continue
		}
		g, ok := byID[o.GameID]
		if !ok && o.Status == added {
			codeRows = append(codeRows, library.CodeRow{Code: o.Code, GameID: o.GameID, Source: library.SourceScan, UpdatedAt: now})
			continue
		}
		if (o.Status != matched && o.Status != added) || !ok {
			continue
		}
		if !written[g.ID] {
			gameRows = append(gameRows, library.CatalogRow(g, now))
			written[g.ID] = true
		}
		row := library.CodeRow{Code: o.Code, GameID: g.ID, Source: library.SourceScan, UpdatedAt: now}
		if o.Variant != "" {
			row.Variant = &o.Variant
		}
		codeRows = append(codeRows, row)
	}
	return gameRows, codeRows, missRows
}
