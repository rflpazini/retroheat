package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/rflpazini/retroheat/internal/catalog"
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

// outcome is what one lookup did to the store, for the run's summary.
type outcome struct {
	Code   string
	Status scanned.Status
	GameID string
	Note   string
}

// apply records eBay's answer for a code. A product that is a game the
// catalog has (judged the way the barcode harvest judges products) becomes a
// matched code; a game the catalog lacks is added as a shelf-only game
// priced by the code; a product matching several games is left unresolved
// rather than guessed, with the candidates named for a person.
func apply(store *scanned.File, games []catalog.Game, res ebay.Resolution, today string) outcome {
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
	id := newID(res, taken)
	store.Games = append(store.Games, scanned.Game{
		ID:       id,
		Title:    res.Name,
		Platform: res.Platform,
		Region:   res.Region,
		Variant:  res.Variant,
		Year:     res.Year,
		Query:    res.Name + " " + platformWords[res.Platform],
		GTIN:     res.Code,
	})
	store.Codes[res.Code] = scanned.Code{Status: scanned.Added, GameID: id, EPID: res.EPID, Product: res.ProductTitle, Checked: today}
	return outcome{Code: res.Code, Status: scanned.Added, GameID: id}
}

// platformWords names each console in every spelling sellers use, as
// catalog/SCHEMA.md asks of every query.
var platformWords = map[catalog.Platform]string{
	catalog.PS2:       `(ps2, "playstation 2")`,
	catalog.PS3:       `(ps3, "playstation 3")`,
	catalog.GameCube:  `(gamecube, "game cube")`,
	catalog.PSP:       `(psp, "playstation portable")`,
	catalog.Vita:      `(vita, psvita)`,
	catalog.N64:       `(n64, "nintendo 64")`,
	catalog.Dreamcast: `dreamcast`,
	catalog.GB:        `(gameboy, "game boy")`,
	catalog.GBC:       `(gbc, "game boy color", "gameboy color")`,
	catalog.GBA:       `(gba, "game boy advance", "gameboy advance")`,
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

// accents folds the accented letters game titles use ("Pokémon", "Ōkami")
// to the ASCII a catalog id is written in. Anything else outside ASCII is
// dropped, which a hyphen then covers.
var accents = strings.NewReplacer(
	"á", "a", "à", "a", "â", "a", "ã", "a", "ä", "a", "å", "a", "ā", "a",
	"é", "e", "è", "e", "ê", "e", "ë", "e", "ē", "e",
	"í", "i", "ì", "i", "î", "i", "ï", "i", "ī", "i",
	"ó", "o", "ò", "o", "ô", "o", "õ", "o", "ö", "o", "ō", "o", "ø", "o",
	"ú", "u", "ù", "u", "û", "u", "ü", "u", "ū", "u",
	"ç", "c", "ñ", "n", "ß", "ss",
)

// slug writes a title the way catalog ids are written: lowercase ASCII
// words joined by hyphens, accents dropped and "&" spelled out.
func slug(s string) string {
	s = accents.Replace(strings.ReplaceAll(strings.ToLower(s), "&", " and "))
	var b strings.Builder
	dash := false
	for _, r := range s {
		switch {
		case r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "game"
	}
	return out
}

func fold(s string) string { return slug(s) }

// run looks up queued codes until the budget or the queue runs out. A
// rate-limited eBay stops the run; a code eBay could not answer for stays
// queued for the next one. Unresolved answers are recorded like any other.
func lookup(ctx context.Context, src resolver, store *scanned.File, games []catalog.Game, codes []string, budget int, today string) ([]outcome, int, error) {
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
			done = append(done, apply(store, mergedGames(games, *store), res, today))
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

// summary is one line per outcome, sorted by code, then the totals.
func summary(done []outcome, waiting int) []string {
	lines := make([]string, 0, len(done)+1)
	counts := map[scanned.Status]int{}
	sorted := slices.Clone(done)
	slices.SortFunc(sorted, func(a, b outcome) int { return strings.Compare(a.Code, b.Code) })
	for _, o := range sorted {
		counts[o.Status]++
		switch o.Status {
		case scanned.Matched, scanned.Added:
			lines = append(lines, fmt.Sprintf("%s %s → %s", o.Code, o.Status, o.GameID))
		default:
			lines = append(lines, fmt.Sprintf("%s %s: %s", o.Code, cmpStatus(o.Status), o.Note))
		}
	}
	lines = append(lines, fmt.Sprintf("looked up %d: %d matched, %d added, %d unresolved; %d still queued",
		len(done), counts[scanned.Matched], counts[scanned.Added], counts[scanned.Unresolved], waiting))
	return lines
}

func cmpStatus(s scanned.Status) string {
	if s == "" {
		return "skipped"
	}
	return string(s)
}
