// Command library builds the game library, the identification layer behind
// the site's scanner, from the release records the crawler collected
// (Redump, VGCollect, the Media Arts Database, No-Intro and Redump DATs), the
// curated catalog and the scan job's games (data/scanned.json), and with
// -push stores it in the database: every game, and every code the library's
// sources print, with the game it names and who said so. The database is the
// only place barcodes live; this command writes no file, and what it prints
// is counts, never a code.
//
// The catalog's own codes, the scans' and the checked reports' are the
// database's (SUPABASE_URL and SUPABASE_SERVICE_ROLE_KEY, the service role):
// they are read first, match the library's records to catalog games, and are
// never pushed from here. Without -push, or with -dry-run, nothing is
// written; without the database the library is matched by titles alone.
//
// -prune, with -push, then deletes the library rows the build left behind
// that nobody needs: not the catalog's, on no shelf, saved list or barcode
// report, without price history, and named by no code once the push has
// written its own.
//
// -compare checks the library against the codes the database knows for the
// catalog. It rebuilds the library without them, so a code can reach a
// catalog game only through the library's titles, and says how many land on
// the same game.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/rflpazini/retroheat/internal/catalog"
	"github.com/rflpazini/retroheat/internal/library"
	"github.com/rflpazini/retroheat/internal/mirror"
	"github.com/rflpazini/retroheat/internal/scanned"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("library", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		recordsDir = fs.String("records", defaultRecords(), "directory of <source>-<platform>.jsonl records from the crawler")
		catalogDir = fs.String("catalog", "./catalog", "directory holding the curated catalog")
		dataDir    = fs.String("data", "./data", "directory holding scanned.json, the scan job's finds")
		compare    = fs.Bool("compare", false, "check the library against the codes the catalog knows")
		push       = fs.Bool("push", false, "write the games and codes to the database")
		dryRun     = fs.Bool("dry-run", false, "with -push, read the database but write nothing")
		prune      = fs.Bool("prune", false, "with -push, delete the library games this build left behind that nobody holds, nothing priced and no code names")
	)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *prune && !*push {
		fmt.Fprintln(stderr, "library: -prune needs -push")
		return 2
	}
	fail := func(code int, what string, err error) int {
		fmt.Fprintf(stderr, "library: %s: %s\n", what, library.Redact(err.Error()))
		return code
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	curated, err := catalog.Load(*catalogDir)
	if err == nil {
		err = catalog.Validate(curated)
	}
	if err != nil {
		return fail(2, "catalog", err)
	}
	store, err := scanned.Read(*dataDir)
	if err != nil {
		return fail(2, "scanned.json", err)
	}
	merged := scanned.Merge(curated, store)
	records, bad, err := library.ReadRecords(*recordsDir)
	if err != nil {
		return fail(2, "records", err)
	}

	var db *mirror.Supabase
	if url, key := os.Getenv("SUPABASE_URL"), os.Getenv("SUPABASE_SERVICE_ROLE_KEY"); url != "" && key != "" {
		db = mirror.NewSupabase(url, key)
	} else if *push || *compare {
		fmt.Fprintln(stderr, "library: -push and -compare need SUPABASE_URL and SUPABASE_SERVICE_ROLE_KEY: the catalog's codes are the database's")
		return 2
	}
	var ownedRows []library.CodeRow
	// What the database holds already: its games keep their ids, which
	// people's shelves hold. Without it a push could give one to another game.
	var prev library.Existing
	if db != nil {
		ownedRows, err = db.LibraryCodesFrom(ctx, ownedSources...)
		if err != nil {
			return fail(1, "read the database's codes", err)
		}
		public, err := db.LibraryCodesFrom(ctx, publicSources...)
		if err != nil {
			return fail(1, "read the library's codes", err)
		}
		held, err := db.AllLibraryGames(ctx)
		if err != nil {
			return fail(1, "read the library's games", err)
		}
		prev = library.Existing{Games: held, Codes: append(slices.Clone(ownedRows), public...)}
	}
	owned := make(map[string]string, len(ownedRows))
	for _, r := range ownedRows {
		owned[r.Code] = r.GameID
	}

	now := time.Now().UTC()
	games := library.WithCodes(merged, ownedRows)
	res := library.BuildOnto(records, games, now.Format(time.DateOnly), prev)
	report(stdout, res, bad)
	if db != nil {
		ids := res.IDs
		fmt.Fprintf(stdout, "ids: %d kept (%d by title, %d by code), %d new; %d of the database's library games not in this build\n",
			ids.ByTitle+ids.ByCode, ids.ByTitle, ids.ByCode, ids.New, ids.Unclaimed)
	}
	if *compare {
		blind := library.Build(records, withoutBarcodes(merged), now.Format(time.DateOnly))
		for _, line := range compareCodes(known(games, owned), blind, merged) {
			fmt.Fprintln(stdout, line)
		}
	}

	p := library.Rows(merged, res, owned, now.Format(time.RFC3339))
	write := *push && !*dryRun
	verb := "would push"
	if write {
		if err := db.UpsertLibraryGames(ctx, p.Games); err != nil {
			return fail(1, "write the games", err)
		}
		// A scan or a report may have taken a code since the first read;
		// it keeps it.
		ownedNow, err := db.LibraryCodesFrom(ctx, ownedSources...)
		if err != nil {
			return fail(1, "read the database's codes again", err)
		}
		var taken int
		p.Codes, taken = library.WithoutOwned(p.Codes, ownedNow)
		p.Owned += taken
		if err := db.UpsertLibraryCodes(ctx, p.Codes); err != nil {
			return fail(1, "write the codes", err)
		}
		verb = "pushed"
	}
	pushed(stdout, verb, p)
	if *prune {
		if err := pruneLeftBehind(ctx, db, res.LeftBehind, prev.Games, p.Codes, write, stdout); err != nil {
			return fail(1, "prune", err)
		}
	}
	if !write {
		fmt.Fprintln(stdout, "dry run: nothing written (-push writes to the database)")
	}
	return 0
}

// pruneLeftBehind deletes the library rows this build left behind that
// nobody needs (library.PlanPrune), once the push has written its codes; or,
// in a dry run, says what it would delete. A read that fails stops it before
// any delete, and a delete refused part way says how many went.
func pruneLeftBehind(ctx context.Context, db *mirror.Supabase, left []string, prev []library.GameRow, pushing []library.CodeRow, write bool, stdout io.Writer) error {
	codes, err := db.LibraryCodesOf(ctx, left)
	if err != nil {
		return fmt.Errorf("read the codes naming the games left behind: %w", err)
	}
	held, err := db.HeldGames(ctx, left)
	if err != nil {
		return fmt.Errorf("read who holds the games left behind: %w", err)
	}
	plan := library.PlanPrune(left, prev, codes, pushing, held)
	verb, keep, n := "would prune", "keep", len(plan.Delete)
	if write {
		verb, keep = "pruned", "kept"
		if n, err = db.DeleteLibraryGames(ctx, plan.Delete); err != nil {
			fmt.Fprintf(stdout, "pruned %d of %d before the database refused\n", n, len(plan.Delete))
			return err
		}
	}
	waiting := ""
	if plan.Waiting > 0 {
		waiting = fmt.Sprintf(", %d on a platform not pushed yet", plan.Waiting)
	}
	fmt.Fprintf(stdout, "%s %d, %s %d held on shelves or priced, %d named by a code, %d the catalog's%s\n",
		verb, n, keep, plan.Held, plan.Coded, plan.InCatalog, waiting)
	return nil
}

// ownedSources are the codes the library never takes: the catalog's, the
// scan job's and the checked reports'.
var ownedSources = []string{library.SourceCatalog, library.SourceScan, library.SourceReport}

// publicSources are the library's own codes, which tie a rebuilt game to the
// row it already has.
var publicSources = []string{library.SourceRedump, library.SourceVGCollect, library.SourceMADB}

func defaultRecords() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "records"
	}
	return filepath.Join(home, ".iclaude", "retroheat-library", "records")
}

func report(w io.Writer, res library.Result, bad int) {
	fmt.Fprintln(w, "platform  games  releases  codes  with code  matched  conflicts")
	var total library.Stats
	for _, s := range res.Stats {
		fmt.Fprintln(w, statsLine(string(s.Platform), s))
		total.Games += s.Games
		total.Releases += s.Releases
		total.Codes += s.Codes
		total.WithCode += s.WithCode
		total.Matched += s.Matched
		total.Conflicts += s.Conflicts
	}
	fmt.Fprintln(w, statsLine("total", total))
	fmt.Fprintf(w, "skipped %d records that are not a game or cannot be placed; %d unreadable lines\n", res.Skipped, bad)
	fmt.Fprintf(w, "%d codes dropped because two games claimed them\n", len(res.Conflicts))
	fmt.Fprintf(w, "%d codes dropped as not a retail code\n", res.NotRetail)
}

func statsLine(name string, s library.Stats) string {
	return fmt.Sprintf("%-8s  %5d  %8d  %5d  %9d  %7d  %9d", name, s.Games, s.Releases, s.Codes, s.WithCode, s.Matched, s.Conflicts)
}

// pushed says what a push wrote, or would write, by count.
func pushed(w io.Writer, verb string, p library.Push) {
	inCatalog := 0
	for _, g := range p.Games {
		if g.InCatalog {
			inCatalog++
		}
	}
	by := p.BySource()
	var parts []string
	for _, s := range library.CodeSources {
		if by[s] > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", s, by[s]))
		}
	}
	fmt.Fprintf(w, "%s %d games (%d in the catalog) and %d codes: %s\n", verb, len(p.Games), inCatalog, len(p.Codes), strings.Join(parts, ", "))
	if p.Owned > 0 || p.Waiting > 0 {
		fmt.Fprintf(w, "%d left to the database's own; %d waiting for their platform\n", p.Owned, p.Waiting)
	}
}

func withoutBarcodes(games []catalog.Game) []catalog.Game {
	out := slices.Clone(games)
	for i := range out {
		out[i].Barcodes = nil
	}
	return out
}

// known is every code the catalog knows and the game it names: its own,
// the scan job's and the database's.
func known(games []catalog.Game, owned map[string]string) map[string]string {
	out := map[string]string{}
	for code, id := range owned {
		out[code] = id
	}
	for _, g := range games {
		for _, bc := range g.Barcodes {
			if code, ok := catalog.NormalizeGTIN(bc.Code); ok {
				out[code] = g.ID
			}
		}
	}
	return out
}

// compareCodes says, for every code the catalog knows, whether the sources
// know it and whether the library puts it on the same game. Counts only.
func compareCodes(known map[string]string, blind library.Result, games []catalog.Game) []string {
	where := map[string]string{}
	for _, f := range blind.Files {
		for _, g := range f.Games {
			for _, r := range g.Releases {
				for _, c := range r.Codes {
					where[c] = g.ID
				}
			}
		}
	}
	dropped := map[string]bool{}
	for _, c := range blind.Conflicts {
		dropped[c.Code] = true
	}
	tracked := map[string]bool{}
	for _, g := range games {
		tracked[g.ID] = true
	}
	var has, same, other, untracked, conflict int
	for code, want := range known {
		got, ok := where[code]
		switch {
		case dropped[code]:
			has++
			conflict++
		case !ok:
		case got == want:
			has++
			same++
		case tracked[got]:
			has++
			other++
		default:
			has++
			untracked++
		}
	}
	pct := 0.0
	if len(known) > 0 {
		pct = 100 * float64(has) / float64(len(known))
	}
	return []string{
		fmt.Sprintf("compare: %d codes the catalog knows; the library has %d (%.1f%%)", len(known), has, pct),
		fmt.Sprintf("  same game %d, another game %d, a game the catalog does not track %d, dropped as a conflict %d", same, other, untracked, conflict),
	}
}
