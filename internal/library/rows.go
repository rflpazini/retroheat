package library

import (
	"io"
	"regexp"
	"slices"
	"strings"

	"github.com/rflpazini/retroheat/internal/catalog"
)

// Push is what one push writes to the database: every game the scanner can
// name and every code, each once.
type Push struct {
	Games []GameRow
	Codes []CodeRow
	// Owned counts the library's codes left out because the database already
	// has them from the catalog, a scan or a checked report.
	Owned int
	// Waiting counts the codes of platforms the catalog does not have yet;
	// they are pushed once it does.
	Waiting int
}

// BySource counts the codes by who said so.
func (p Push) BySource() map[string]int {
	out := map[string]int{}
	for _, c := range p.Codes {
		out[c.Source]++
	}
	return out
}

// box is what the library knows of a code: the game and the box it is on.
type box struct {
	game, source   string
	region, serial string
}

// Rows turns a build into the rows a push writes: every game the catalog
// serves (games, with the scan job's) and every game only the library has,
// and the library's own codes, each by the most trusted source that printed
// it, with the region and serial on that box. A code owned names is left to
// the database, which has it from the catalog, a scan or a checked report:
// those are never pushed from here. The library's games and codes wait while
// the catalog lacks their platform.
func Rows(games []catalog.Game, res Result, owned map[string]string, now string) Push {
	var p Push
	inCatalog := map[string]bool{}
	for _, g := range games {
		inCatalog[g.ID] = true
	}
	years := map[string]int{}
	boxes := map[string]box{}
	for _, f := range res.Files {
		if !f.Platform.Valid() {
			for _, g := range f.Games {
				for _, r := range g.Releases {
					p.Waiting += len(r.Codes)
				}
			}
			continue
		}
		for _, g := range f.Games {
			years[g.ID] = g.Year
			if !inCatalog[g.ID] {
				p.Games = append(p.Games, GameRow{ID: g.ID, Title: g.Title, Platform: f.Platform, Region: regionOf(g.Region), Year: yearOf(g.Year), UpdatedAt: now})
			}
			for _, r := range g.Releases {
				for _, c := range r.Codes {
					boxes[c] = box{game: g.ID, source: sourceOf(r.From), region: string(r.Region), serial: r.Serial}
				}
			}
		}
	}
	for _, g := range games {
		row := CatalogRow(g, now)
		if row.Year == nil {
			row.Year = yearOf(years[g.ID])
		}
		p.Games = append(p.Games, row)
	}
	for code, b := range boxes {
		switch {
		case owned[code] != "":
			p.Owned++
		case b.source == "":
		default:
			p.Codes = append(p.Codes, CodeRow{Code: code, GameID: b.game, Region: regionOf(catalog.Region(b.region)), Serial: stringOf(b.serial), Source: b.source, UpdatedAt: now})
		}
	}
	slices.SortFunc(p.Games, func(a, b GameRow) int { return strings.Compare(a.ID, b.ID) })
	slices.SortFunc(p.Codes, func(a, b CodeRow) int { return strings.Compare(a.Code, b.Code) })
	return p
}

// CatalogRow is a catalog game's library_games row.
func CatalogRow(g catalog.Game, now string) GameRow {
	year := 0
	if g.Info != nil {
		year = g.Info.Year
	}
	return GameRow{ID: g.ID, Title: g.Title, Platform: g.Platform, Region: regionOf(g.Region), Year: yearOf(year), InCatalog: true, UpdatedAt: now}
}

// WithCodes returns games with the codes rows give them added to their
// barcodes, each with its own edition, so a build matches by them and a
// harvest knows what an entry has. Codes of games not in games, or already
// listed, are left out. games is not changed.
func WithCodes(games []catalog.Game, rows []CodeRow) []catalog.Game {
	out := slices.Clone(games)
	index := map[string]int{}
	listed := map[string]bool{}
	for i, g := range out {
		index[g.ID] = i
		for _, bc := range g.Barcodes {
			if code, ok := catalog.NormalizeGTIN(bc.Code); ok {
				listed[code] = true
			}
		}
	}
	rows = slices.Clone(rows)
	slices.SortFunc(rows, func(a, b CodeRow) int { return strings.Compare(a.Code, b.Code) })
	for _, r := range rows {
		i, ok := index[r.GameID]
		if !ok || listed[r.Code] {
			continue
		}
		bc := catalog.Barcode{Code: r.Code}
		if r.Variant != nil && *r.Variant != out[i].Variant && *r.Variant != catalog.VariantNone {
			bc.Variant = *r.Variant
		}
		out[i].Barcodes = append(slices.Clip(out[i].Barcodes), bc)
		listed[r.Code] = true
	}
	return out
}

// CodeRowOf is the library_codes row of one of a catalog entry's codes: its
// 13-digit form and the edition printed on that box. False for a code that
// is not one.
func CodeRowOf(g catalog.Game, bc catalog.Barcode, source, now string) (CodeRow, bool) {
	code, ok := catalog.NormalizeGTIN(bc.Code)
	if !ok {
		return CodeRow{}, false
	}
	return CodeRow{Code: code, GameID: g.ID, Variant: variantOf(bc, g), Source: source, UpdatedAt: now}, true
}

// sourceOf is the most trusted source of a box among the ones that print
// codes (the DATs carry none).
func sourceOf(from []string) string {
	best := ""
	for _, f := range from {
		name, _, _ := strings.Cut(f, ":")
		if !slices.Contains([]string{SourceRedump, SourceVGCollect, SourceMADB}, name) {
			continue
		}
		if best == "" || rankOf(name) < rankOf(best) {
			best = name
		}
	}
	return best
}

// variantOf is a code's edition as barcodes.json names it: its own, else
// the entry's, none for none.
func variantOf(bc catalog.Barcode, g catalog.Game) *catalog.Variant {
	v := bc.Variant
	if v == "" {
		v = g.Variant
	}
	if v == "" || v == catalog.VariantNone {
		return nil
	}
	return &v
}

func regionOf(r catalog.Region) *catalog.Region {
	if r == "" {
		return nil
	}
	return &r
}

func yearOf(y int) *int {
	if y == 0 {
		return nil
	}
	return &y
}

func stringOf(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// aCode is any run of digits long enough to be a barcode.
var aCode = regexp.MustCompile(`\d{8,}`)

// Redact hides every code in s. Errors quote what they were given (a URL
// with the codes asked for, a database's duplicate key), and what a job
// prints lands in logs anyone can read.
func Redact(s string) string { return aCode.ReplaceAllString(s, "<code>") }

// WithoutOwned leaves out the public sources' rows for codes owned names (the
// catalog's, a scan's or a report's), returning what is left and how many it
// dropped. A push reads the owned codes again just before it writes, so a
// code a scan or a report took while it ran stays theirs.
func WithoutOwned(rows, owned []CodeRow) ([]CodeRow, int) {
	taken := make(map[string]bool, len(owned))
	for _, o := range owned {
		taken[o.Code] = true
	}
	kept := make([]CodeRow, 0, len(rows))
	for _, r := range rows {
		if SourceRank(r.Source) == 0 && taken[r.Code] {
			continue
		}
		kept = append(kept, r)
	}
	return kept, len(rows) - len(kept)
}

// Redacting is w with every code hidden from what is written through it. A
// write is redacted whole, so a code is hidden when one write carries all of
// it, as each fmt.Fprint call does.
func Redacting(w io.Writer) io.Writer { return redacting{w} }

type redacting struct{ w io.Writer }

func (r redacting) Write(p []byte) (int, error) {
	if _, err := io.WriteString(r.w, Redact(string(p))); err != nil {
		return 0, err
	}
	return len(p), nil
}
