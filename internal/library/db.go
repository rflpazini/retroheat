package library

import "github.com/rflpazini/retroheat/internal/catalog"

// Where a code in the database came from, in the order a code is trusted:
// the curated catalog, then a scan eBay placed, then a person's pairing the
// owner checked, then the public sources. supabase/migrations/0009_library.sql
// checks library_codes.source against this list.
const (
	SourceCatalog   = "catalog"
	SourceScan      = "scan"
	SourceRedump    = "redump"
	SourceVGCollect = "vgcollect"
	SourceMADB      = "madb"
	SourceReport    = "report"
)

// SourceRank is how far a source is trusted with a code, highest first: a
// row from one source never overwrites or downgrades a row of a higher one.
// The public sources (Redump, VGCollect, the Media Arts Database) rank alike,
// below everything the project checked itself.
func SourceRank(source string) int {
	switch source {
	case SourceCatalog:
		return 3
	case SourceScan:
		return 2
	case SourceReport:
		return 1
	}
	return 0
}

// CodeSources is every value library_codes.source takes.
var CodeSources = []string{SourceCatalog, SourceScan, SourceRedump, SourceVGCollect, SourceMADB, SourceReport}

// Limits the database's functions enforce, mirrored here and in the site's
// code (web/src/lib/library.ts): lookups one person may make a day, and games
// one games_by_ids call returns.
const (
	LookupsPerDay = 3000
	GamesPerCall  = 500
)

// GameRow is a library_games row: every game the scanner can name, the
// catalog's (InCatalog, under the catalog's id) and the library's. Every
// column is always written, an unknown region as null, but an unknown year,
// which is left out (mirror.UpsertLibraryGames batches those rows apart).
type GameRow struct {
	ID       string           `json:"id"`
	Title    string           `json:"title"`
	Platform catalog.Platform `json:"platform"`
	Region   *catalog.Region  `json:"region"`
	// Year is left out of the row when unknown, so a writer that does not
	// know it never blanks the year the library gave the game.
	Year      *int   `json:"year,omitempty"`
	InCatalog bool   `json:"in_catalog"`
	UpdatedAt string `json:"updated_at"`
}

// CodeRow is a library_codes row: one code, the game it names, the region
// and serial printed on that box, the catalog's edition for a reprint's
// code, and who said so.
type CodeRow struct {
	Code      string           `json:"code"`
	GameID    string           `json:"game_id"`
	Region    *catalog.Region  `json:"region"`
	Serial    *string          `json:"serial"`
	Variant   *catalog.Variant `json:"variant"`
	Source    string           `json:"source"`
	UpdatedAt string           `json:"updated_at"`
}

// MissRow is a barcode_misses row: a code eBay could not place, the day the
// scan job asked, and why, so the job waits before spending calls on it again.
type MissRow struct {
	Code    string  `json:"code"`
	Checked string  `json:"checked"`
	Reason  *string `json:"reason"`
}
