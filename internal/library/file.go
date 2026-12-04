// Package library is the identification layer behind the scanner: every
// retail release of a platform that public sources know, grouped into games,
// with the barcodes printed on each box. It names games; it prices none. A
// library game is priced only once someone keeps it on a shelf, and then
// joins the catalog the site serves as a shelf-only entry.
//
// cmd/library builds it from the crawled source records and stores it in the
// database, the only place its barcodes live: nothing here writes a file.
package library

import (
	"cmp"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/rflpazini/retroheat/internal/catalog"
)

// MaxIDLength caps an id, as the catalog's ids are capped.
const MaxIDLength = 120

// Source credits where a file's releases came from.
type Source struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// Release is one box: its region, serial and the codes printed on it, and
// the source records that describe it ("redump:27330").
type Release struct {
	Region catalog.Region `json:"region"`
	Serial string         `json:"serial,omitempty"`
	Codes  []string       `json:"codes,omitempty"`
	From   []string       `json:"from"`
}

// Game is one title on one platform, every region's releases together. Its
// id is the catalog's when the catalog tracks the game.
type Game struct {
	ID       string         `json:"id"`
	Title    string         `json:"title"`
	Region   catalog.Region `json:"region"`
	Year     int            `json:"year,omitempty"`
	Releases []Release      `json:"releases"`
}

// File is one platform's library.
type File struct {
	Platform catalog.Platform `json:"platform"`
	AsOf     string           `json:"as_of"`
	Sources  []Source         `json:"sources"`
	Games    []Game           `json:"games"`
}

// regionOrder is the order a game's own region is picked in, and releases
// are listed in; a release of none of them (Korea, Brazil) comes last.
var regionOrder = []catalog.Region{catalog.RegionNTSCU, catalog.RegionPAL, catalog.RegionNTSCJ, ""}

func regionRank(r catalog.Region) int {
	if i := slices.Index(regionOrder, r); i >= 0 {
		return i
	}
	return len(regionOrder)
}

var (
	idRe       = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)
	platformRe = regexp.MustCompile(`^[a-z0-9]+$`)
)

// Validate checks a file the way catalog.Validate checks the catalog, and
// reports every problem at once. The platform need not be one the catalog
// tracks yet: the library may run ahead of it.
func Validate(f File) error {
	var errs []error
	if !platformRe.MatchString(string(f.Platform)) {
		errs = append(errs, fmt.Errorf("platform %q: must be a lowercase id", f.Platform))
	}
	seen := map[string]bool{}
	owner := map[string]string{}
	for _, g := range f.Games {
		errs = append(errs, validateGame(g, f.Platform, seen, owner)...)
	}
	return errors.Join(errs...)
}

func validateGame(g Game, p catalog.Platform, seen map[string]bool, owner map[string]string) []error {
	var errs []error
	if !idRe.MatchString(g.ID) {
		errs = append(errs, fmt.Errorf("id %q: must be a lowercase slug", g.ID))
	}
	if !strings.HasSuffix(g.ID, "-"+string(p)) {
		errs = append(errs, fmt.Errorf("id %q: must end in -%s", g.ID, p))
	}
	if len(g.ID) > MaxIDLength {
		errs = append(errs, fmt.Errorf("id %q: longer than %d", g.ID, MaxIDLength))
	}
	if seen[g.ID] {
		errs = append(errs, fmt.Errorf("id %q: duplicated", g.ID))
	}
	seen[g.ID] = true
	if strings.TrimSpace(g.Title) == "" {
		errs = append(errs, fmt.Errorf("%s: title is required", g.ID))
	}
	if regionRank(g.Region) == len(regionOrder) {
		errs = append(errs, fmt.Errorf("%s: unknown region %q", g.ID, g.Region))
	}
	// The catalog's own bound: a library game on a shelf joins the catalog.
	if g.Year != 0 && !plausibleYear(g.Year) {
		errs = append(errs, fmt.Errorf("%s: implausible release year %d", g.ID, g.Year))
	}
	if len(g.Releases) == 0 {
		errs = append(errs, fmt.Errorf("%s: no releases", g.ID))
	}
	for _, r := range g.Releases {
		if regionRank(r.Region) == len(regionOrder) {
			errs = append(errs, fmt.Errorf("%s: release has unknown region %q", g.ID, r.Region))
		}
		if len(r.From) == 0 {
			errs = append(errs, fmt.Errorf("%s: release has no source", g.ID))
		}
		for _, c := range r.Codes {
			if n, ok := catalog.NormalizeGTIN(c); !ok || n != c {
				errs = append(errs, fmt.Errorf("%s: code %q is not a normalized 13-digit code", g.ID, c))
				continue
			}
			if prev, taken := owner[c]; taken && prev != g.ID {
				errs = append(errs, fmt.Errorf("%s: code %s already belongs to %s", g.ID, c, prev))
				continue
			}
			owner[c] = g.ID
		}
	}
	return errs
}

// sorted returns a deep copy of f in a fixed order: games by id, releases by
// region then serial, codes and sources sorted.
func sorted(f File) File {
	if f.Sources == nil {
		f.Sources = []Source{}
	}
	f.Sources = slices.Clone(f.Sources)
	slices.SortFunc(f.Sources, func(a, b Source) int { return strings.Compare(a.Name, b.Name) })
	games := make([]Game, len(f.Games))
	for i, g := range f.Games {
		rels := make([]Release, len(g.Releases))
		for j, r := range g.Releases {
			r.Codes = slices.Sorted(slices.Values(r.Codes))
			r.From = slices.Sorted(slices.Values(r.From))
			rels[j] = r
		}
		slices.SortFunc(rels, compareReleases)
		g.Releases = rels
		games[i] = g
	}
	slices.SortFunc(games, func(a, b Game) int { return strings.Compare(a.ID, b.ID) })
	f.Games = games
	return f
}

func compareReleases(a, b Release) int {
	return cmp.Or(
		cmp.Compare(regionRank(a.Region), regionRank(b.Region)),
		strings.Compare(a.Serial, b.Serial),
		slices.Compare(a.Codes, b.Codes),
		slices.Compare(a.From, b.From),
	)
}
