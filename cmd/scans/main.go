// Command scans looks up the barcodes people scanned that the library did not
// know, and keeps what each one is in the library's tables: a box of a game
// the catalog has, a game only the library has (that game, under the
// library's id), a game it lacks (added to data/scanned.json as a
// shelf-only entry priced by its title), or a code eBay cannot place, with
// the reason, asked again after -retry-days. A box scanned today scans to its
// game for everyone from then on, without anyone's phone ever calling eBay.
//
// Barcodes live only in the database (SUPABASE_URL and
// SUPABASE_SERVICE_ROLE_KEY, the service role), so the job needs it. Nothing
// it writes to data/ or prints names a code.
//
// The codes come from the scanner's lookup queue in Supabase, from -codes,
// or from -codes-file, which takes Price check's downloaded list or any file
// with one code per line.
package main

import (
	"context"
	"encoding/csv"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/rflpazini/retroheat/internal/catalog"
	"github.com/rflpazini/retroheat/internal/library"
	"github.com/rflpazini/retroheat/internal/mirror"
	"github.com/rflpazini/retroheat/internal/provider/ebay"
	"github.com/rflpazini/retroheat/internal/scanned"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("scans", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		dataDir    = fs.String("data", "./data", "directory holding scanned.json and the collector output")
		catalogDir = fs.String("catalog", "./catalog", "directory holding the curated catalog")
		codesFlag  = fs.String("codes", "", "comma-separated barcodes to look up, besides the queue")
		codesFile  = fs.String("codes-file", "", "a file of barcodes: Price check's CSV (its barcode column) or one code per line")
		budgetN    = fs.Int("budget", 120, "most Browse calls to spend; each code costs up to 2")
		retryDays  = fs.Int("retry-days", 30, "days before an unresolved code is asked about again")
		noQueue    = fs.Bool("no-queue", false, "skip the Supabase queue even when its credentials are set")
		dryRun     = fs.Bool("dry-run", false, "look the codes up and report, but write nothing")
	)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *budgetN < callsPerCode || *retryDays < 1 {
		fmt.Fprintf(stderr, "scans: -budget must be at least %d and -retry-days at least 1\n", callsPerCode)
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	games, err := catalog.Load(*catalogDir)
	if err == nil {
		err = catalog.Validate(games)
	}
	if err != nil {
		fmt.Fprintln(stderr, "scans: catalog:", err)
		return 2
	}
	store, err := scanned.Read(*dataDir)
	if err != nil {
		fmt.Fprintln(stderr, "scans:", err)
		return 2
	}

	// The library's tables answer first and keep eBay's answers; the queue
	// is read from the same database. All of it needs the service role.
	url, key := os.Getenv("SUPABASE_URL"), os.Getenv("SUPABASE_SERVICE_ROLE_KEY")
	if url == "" || key == "" {
		fmt.Fprintln(stderr, "scans: set SUPABASE_URL and SUPABASE_SERVICE_ROLE_KEY: the library's tables answer first and keep every answer")
		return 2
	}
	db := mirror.NewSupabase(url, key)
	var asked []string
	if !*noQueue {
		reqs, err := db.BarcodeRequests(ctx)
		if err != nil {
			// The queue is one source; codes passed by hand still go ahead.
			fmt.Fprintln(stderr, "scans: lookup queue not read:", library.Redact(err.Error()))
		}
		for _, r := range reqs {
			asked = append(asked, r.Code)
		}
	}
	if *codesFile != "" {
		codes, err := readCodes(*codesFile)
		if err != nil {
			fmt.Fprintln(stderr, "scans:", library.Redact(err.Error()))
			return 2
		}
		asked = append(asked, codes...)
	}
	for _, c := range strings.Split(*codesFlag, ",") {
		if c = strings.TrimSpace(c); c != "" {
			asked = append(asked, c)
		}
	}

	now := time.Now().UTC()
	today := now.Format(time.DateOnly)
	merged := scanned.Merge(games, store)
	todo := queue(asked)
	var settled []outcome
	if len(todo) > 0 {
		// Without the library's answers eBay is not asked: it could spend
		// calls on codes the library knows, or missed lately.
		hits, err := db.LookupCodes(ctx, todo)
		if err != nil {
			fmt.Fprintln(stderr, "scans: the library was not read:", library.Redact(err.Error()))
			return 1
		}
		settled, todo = fromDatabase(hits, merged, todo)
		misses, err := db.BarcodeMisses(ctx, todo)
		if err != nil {
			fmt.Fprintln(stderr, "scans: the misses were not read:", library.Redact(err.Error()))
			return 1
		}
		todo = due(todo, misses, now, time.Duration(*retryDays)*24*time.Hour)
	}

	// finish reports the run and keeps what eBay taught: a game it found in
	// scanned.json, without its code, and every answer in the library's
	// tables. The library's own answers are already there. eBay's calls are
	// spent either way, so a failure further on keeps what came before it.
	found := len(store.Games)
	finish := func(looked []outcome, waiting int) int {
		for _, line := range summary(append(slices.Clone(settled), looked...), waiting) {
			fmt.Fprintln(stdout, line)
		}
		if *dryRun || len(looked) == 0 {
			return 0
		}
		if len(store.Games) > found {
			store.AsOf = today
			if err := scanned.Write(*dataDir, store); err != nil {
				fmt.Fprintln(stderr, "scans:", library.Redact(err.Error()))
				return 1
			}
		}
		gameRows, codeRows, missRows := toDatabase(looked, scanned.Merge(games, store), now.Format(time.RFC3339), today)
		if err := db.UpsertLibraryGames(ctx, gameRows); err != nil {
			fmt.Fprintln(stderr, "scans: games not stored:", library.Redact(err.Error()))
			return 1
		}
		if err := db.UpsertLibraryCodes(ctx, codeRows); err != nil {
			fmt.Fprintln(stderr, "scans: codes not stored:", library.Redact(err.Error()))
			return 1
		}
		if err := db.UpsertBarcodeMisses(ctx, missRows); err != nil {
			fmt.Fprintln(stderr, "scans: misses not stored:", library.Redact(err.Error()))
			return 1
		}
		return 0
	}

	if len(todo) == 0 {
		if len(settled) == 0 {
			fmt.Fprintln(stdout, "nothing to look up")
			return 0
		}
		return finish(nil, 0)
	}

	id, secret := os.Getenv("EBAY_CLIENT_ID"), os.Getenv("EBAY_CLIENT_SECRET")
	if id == "" || secret == "" {
		if code := finish(nil, len(todo)); code != 0 {
			return code
		}
		fmt.Fprintf(stderr, "scans: %d codes to look up; set EBAY_CLIENT_ID and EBAY_CLIENT_SECRET\n", len(todo))
		return 2
	}
	var opts []ebay.Option
	if base := os.Getenv("EBAY_BASE_URL"); base != "" {
		opts = append(opts, ebay.WithBaseURL(base))
	}
	client := ebay.New(id, secret, opts...)

	looked, waiting, lookErr := lookup(ctx, client, db.LibraryGamesOn, &store, games, todo, *budgetN)
	if code := finish(looked, waiting); code != 0 {
		return code
	}
	if lookErr != nil {
		fmt.Fprintln(stderr, "scans: stopped early:", library.Redact(lookErr.Error()))
		return 1
	}
	return 0
}

// readCodes reads a CSV with a "barcode" column (Price check's download, or
// a RetroHeat collection export), or else takes the first field of every line.
func readCodes(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return parseCodes(f)
}

func parseCodes(r io.Reader) ([]string, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	cr.TrimLeadingSpace = true
	col := 0
	var out []string
	for line := 0; ; line++ {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("codes file line %d: %w", line+1, err)
		}
		if line == 0 {
			header := false
			for i, h := range rec {
				if strings.EqualFold(strings.TrimSpace(h), "barcode") {
					col, header = i, true
				}
			}
			if header {
				continue
			}
		}
		if col < len(rec) {
			if v := strings.TrimSpace(rec[col]); v != "" {
				out = append(out, v)
			}
		}
	}
}
