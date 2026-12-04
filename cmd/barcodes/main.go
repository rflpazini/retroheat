// Command barcodes finds the codes printed on each catalog entry's box in
// eBay's catalog, so the site's scanner can tell which game a box is, and
// keeps them in the database: library_codes, the only place barcodes live.
//
// A listing on eBay is often attached to an eBay product, one per edition,
// and the product carries the codes printed on that edition's box. For every
// entry the command runs the entry's own search, tallies the products of the
// listings the classifier keeps, reads each well-attested product once, and
// stores the codes as the catalog's. Reprints an entry keeps out of its
// prices (Greatest Hits and the like) get a search of their own, so their
// boxes scan too. With -reports it instead reviews the pairings people made
// by hand in the scanner, checking each against eBay before it is stored as
// a report's; with -rejudge it takes out, with no call, the codes today's
// rules turn down.
//
// It needs the database (SUPABASE_URL and SUPABASE_SERVICE_ROLE_KEY, the
// service role), and looks after the codes the catalog and reports gave
// there, never the scans' or the public sources'. What it prints never names
// a code: every line goes through library.Redacting.
//
// Searches and item reads draw on the same daily Browse quota as the
// collector, so by default a run spends only what is left after the next
// collector run's share, and remembers what it learned in -cache (a local
// file, never committed) so the next day carries on where this one stopped.
package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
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

	"github.com/rflpazini/retroheat/internal/budget"
	"github.com/rflpazini/retroheat/internal/catalog"
	"github.com/rflpazini/retroheat/internal/library"
	"github.com/rflpazini/retroheat/internal/mirror"
	"github.com/rflpazini/retroheat/internal/provider"
	"github.com/rflpazini/retroheat/internal/provider/ebay"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

// cacheSchema changes when the cache's shape does; an older cache is
// ignored rather than misread.
const cacheSchema = 1

type cacheFile struct {
	Schema   int                     `json:"schema"`
	Games    map[string]found        `json:"games"`
	Products map[string]ebay.Product `json:"products"`
}

// failuresInARow is how many games in a row may fail before the run stops:
// one bad answer is that game's problem, a run of them is eBay's.
const failuresInARow = 5

func run(args []string, stdout, stderr io.Writer) int {
	stdout, stderr = library.Redacting(stdout), library.Redacting(stderr)
	fs := flag.NewFlagSet("barcodes", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		catalogDir  = fs.String("catalog", "./catalog", "directory holding the game catalog")
		platforms   = fs.String("platforms", "", "comma-separated platforms to process (default: all)")
		onlyIDs     = fs.String("only", "", "comma-separated entry ids to process")
		limit       = fs.Int("limit", 0, "ask eBay about at most this many entries (0: no limit), for a pilot; remembered answers do not count")
		force       = fs.Bool("force", false, "ask again about entries that already have codes; codes are only ever added (-rejudge removes)")
		dryRun      = fs.Bool("dry-run", false, "ask eBay and report, but write nothing to the database")
		budgetN     = fs.Int("budget", 0, "most Browse calls to spend (0: what is left today minus -reserve)")
		reserve     = fs.Int("reserve", -1, "calls to leave for the collector when -budget is 0 (-1: a catalog's worth for every scheduled scrape that has not finished since the quota reset)")
		repo        = fs.String("repo", "", "GitHub owner/name whose scrape history says which runs are done (default: the checkout's origin)")
		minListings = fs.Int("min-listings", 3, "kept listings a product needs before its codes are trusted")
		maxProducts = fs.Int("max-products", 4, "most products read per search")
		cachePath   = fs.String("cache", "./.cache/barcodes.json", "what earlier runs learned, so a run can resume")
		reports     = fs.Bool("reports", false, "review the pairings people made in the scanner instead of harvesting")
		rejudgeOnly = fs.Bool("rejudge", false, "re-check the stored codes against the products in -cache, with no calls, and drop the ones today's rules turn down")
		verbose     = fs.Bool("v", false, "print every entry, including those with no codes and rejected products")
	)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *budgetN < 0 || *limit < 0 || *minListings < 1 || *maxProducts < 1 {
		fmt.Fprintln(stderr, "barcodes: -budget and -limit cannot be negative, and -min-listings and -max-products must be at least 1")
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	curated, err := catalog.Load(*catalogDir)
	if err == nil {
		err = catalog.Validate(curated)
	}
	if err != nil {
		fmt.Fprintln(stderr, "barcodes: catalog:", err)
		return 2
	}

	url, key := os.Getenv("SUPABASE_URL"), os.Getenv("SUPABASE_SERVICE_ROLE_KEY")
	if url == "" || key == "" {
		fmt.Fprintln(stderr, "barcodes: set SUPABASE_URL and SUPABASE_SERVICE_ROLE_KEY (Project Settings → API → service_role): the catalog's codes live in the database")
		return 2
	}
	db := mirror.NewSupabase(url, key)
	had, err := db.LibraryCodesFrom(ctx, curatedSources...)
	if err != nil {
		fmt.Fprintln(stderr, "barcodes: the database's codes were not read:", err)
		return 1
	}
	games := library.WithCodes(curated, had)

	// save stores what a run decided, unless it is a dry run.
	save := func(codes map[string][]catalog.Barcode, source string) error {
		if *dryRun || len(codes) == 0 {
			return nil
		}
		stored, removed, err := saveCodes(ctx, db, games, had, codes, source, time.Now().UTC().Format(time.RFC3339))
		if err != nil {
			return err
		}
		fmt.Fprintf(stdout, "stored %d codes for %d entries; removed %d\n", stored, len(codes), removed)
		return nil
	}

	if *rejudgeOnly {
		cache := loadCache(*cachePath)
		codes, dropped := rejudge(games, cache.Products)
		for _, d := range dropped {
			fmt.Fprintln(stdout, d)
		}
		fmt.Fprintf(stdout, "%d codes dropped from %d entries\n", len(dropped), len(codes))
		if *dryRun {
			return 0
		}
		if err := save(codes, library.SourceCatalog); err != nil {
			fmt.Fprintln(stderr, "barcodes:", err)
			return 1
		}
		// The remembered answers follow the database, or the next harvest
		// would hand the dropped codes straight back.
		pruneCache(cache, games)
		if err := saveCache(*cachePath, cache); err != nil {
			fmt.Fprintln(stderr, "barcodes: cache:", err)
			return 1
		}
		return 0
	}

	id, secret := os.Getenv("EBAY_CLIENT_ID"), os.Getenv("EBAY_CLIENT_SECRET")
	if id == "" || secret == "" {
		fmt.Fprintln(stderr, "barcodes: set EBAY_CLIENT_ID and EBAY_CLIENT_SECRET")
		return 2
	}
	var opts []ebay.Option
	if base := os.Getenv("EBAY_BASE_URL"); base != "" {
		opts = append(opts, ebay.WithBaseURL(base))
	}
	client := ebay.New(id, secret, opts...)

	calls := *budgetN
	if calls == 0 {
		left, reset, err := client.CallsLeft(ctx)
		if err != nil {
			fmt.Fprintln(stderr, "barcodes:", err, "(pass -budget to set it by hand)")
			return 1
		}
		keep := *reserve
		if keep < 0 {
			now := time.Now()
			finished, err := scrapeHistory(ctx, *repo, *catalogDir, quotaDayStart(now, reset))
			if err != nil {
				fmt.Fprintf(stderr, "barcodes: cannot tell which of today's scrapes have run (%v), so both count as still to come\n", err)
			}
			due := scrapesDue(now, reset, finished)
			keep = due * (len(games) + perRunMargin)
			fmt.Fprintf(stderr, "barcodes: %d scheduled scrape(s) still to run before the quota resets\n", due)
		}
		calls = left - keep
		if calls <= 0 {
			when := "the quota resets"
			if !reset.IsZero() {
				when = reset.Local().Format("Mon 15:04")
			}
			fmt.Fprintf(stderr, "barcodes: %d Browse calls left today and the collector needs %d; try after %s\n", left, keep, when)
			return 1
		}
		fmt.Fprintf(stderr, "barcodes: %d calls left today, %d kept for the collector, spending at most %d\n", left, keep, calls)
	}
	b := budget.New(calls)

	if *reports {
		return runReports(ctx, client, db, games, b, save, stdout, stderr)
	}

	todo, err := selectGames(games, *platforms, *onlyIDs, *force)
	if err != nil {
		fmt.Fprintln(stderr, "barcodes:", err)
		return 2
	}

	cache := loadCache(*cachePath)
	// Whatever was learned is kept however the run ends, so a stopped run
	// never pays for the same answers twice.
	defer func() {
		if err := saveCache(*cachePath, cache); err != nil {
			fmt.Fprintln(stderr, "barcodes: cache:", err)
		}
	}()
	carrying := carriedBy(cache.Products)
	s := settings{minListings: *minListings, maxProducts: *maxProducts}
	harvested := map[string]found{}
	var stopped error
	asked, failed := 0, 0
	for i, g := range todo {
		// -force asks again; otherwise a game already asked about under the
		// same query is not paid for twice, and what it found is held to
		// today's rules.
		if f, ok := cache.Games[g.ID]; ok && f.Query == g.Ebay.Query && !*force {
			f.Codes = stillVouched(g, f.Codes, carrying)
			harvested[g.ID] = f
			continue
		}
		// Past the limit only remembered answers are used, so a pilot still
		// reports every entry it has already asked about.
		if *limit > 0 && asked == *limit {
			continue
		}
		asked++
		f, err := harvestGame(ctx, client, g, b, cache.Products, s)
		if errors.Is(err, errBudget) || errors.Is(err, provider.ErrRateLimited) || ctx.Err() != nil {
			stopped = cmp.Or(ctx.Err(), err)
			fmt.Fprintf(stderr, "barcodes: stopped at %s (%d of %d): %v\n", g.ID, i+1, len(todo), stopped)
			break
		}
		if err != nil {
			failed++
			fmt.Fprintf(stderr, "barcodes: %s: %v; asked again next run\n", g.ID, err)
			if failed == failuresInARow {
				stopped = err
				fmt.Fprintf(stderr, "barcodes: %d games in a row failed; stopping\n", failed)
				break
			}
			continue
		}
		failed = 0
		harvested[g.ID] = f
		if !f.Retry {
			cache.Games[g.ID] = f
		}
		if asked%10 == 0 {
			if err := saveCache(*cachePath, cache); err != nil {
				fmt.Fprintln(stderr, "barcodes: cache:", err)
				return 1
			}
		}
	}

	codes, conflicts := assign(games, harvested)
	report(stdout, todo, harvested, codes, conflicts, b.Used(), *verbose)

	if err := save(codes, library.SourceCatalog); err != nil {
		fmt.Fprintln(stderr, "barcodes:", err)
		return 1
	}
	switch {
	case errors.Is(stopped, errBudget):
		fmt.Fprintln(stdout, "\nthe day's share is spent; run again after the quota resets and it carries on from -cache")
	case errors.Is(stopped, provider.ErrRateLimited):
		fmt.Fprintln(stdout, "\neBay is rate limiting; run again later and it carries on from -cache")
	case stopped != nil:
		return 1
	}
	return 0
}

func runReports(ctx context.Context, src source, db *mirror.Supabase, games []catalog.Game, b *budget.Budget, save func(map[string][]catalog.Barcode, string) error, stdout, stderr io.Writer) int {
	rs, err := db.BarcodeReports(ctx)
	if err != nil {
		fmt.Fprintln(stderr, "barcodes:", err)
		return 1
	}
	// Who holds each reported code now, whatever the source: a scan's code
	// is never a report's to take.
	held, err := db.LookupCodes(ctx, reportedCodes(rs))
	if err != nil {
		fmt.Fprintln(stderr, "barcodes:", err)
		return 1
	}
	// A stop part-way (budget, rate limit, interrupt) keeps what was
	// confirmed before it; anything else is a failure.
	accepted, notes, err := review(ctx, src, games, rs, held, b)
	partial := errors.Is(err, errBudget) || errors.Is(err, provider.ErrRateLimited) || ctx.Err() != nil
	if err != nil && !partial {
		fmt.Fprintln(stderr, "barcodes:", err)
		return 1
	}
	n := 0
	for _, bcs := range accepted {
		n += len(bcs)
	}
	fmt.Fprintf(stdout, "%d pairings from people, %d codes confirmed, %d calls spent\n", len(rs), n, b.Used())
	for _, note := range notes {
		fmt.Fprintln(stdout, "  ", note)
	}
	if partial {
		fmt.Fprintf(stdout, "stopped part-way (%v); the rest wait for the next run\n", err)
	}
	if err := save(withExisting(games, accepted), library.SourceReport); err != nil {
		fmt.Fprintln(stderr, "barcodes:", err)
		return 1
	}
	return 0
}

// selectGames narrows the catalog to what this run should ask about: by
// platform and id, skipping entries that already list codes unless forced.
func selectGames(games []catalog.Game, platforms, only string, force bool) ([]catalog.Game, error) {
	onPlatform := set(platforms)
	ids := set(only)
	known := map[string]bool{}
	for _, g := range games {
		known[g.ID] = true
	}
	for id := range ids {
		if !known[id] {
			return nil, fmt.Errorf("no such catalog entry: %s", id)
		}
	}
	var todo []catalog.Game
	for _, g := range games {
		switch {
		case len(onPlatform) > 0 && !onPlatform[string(g.Platform)]:
		case len(ids) > 0 && !ids[g.ID]:
		case len(g.Barcodes) > 0 && !force:
		default:
			todo = append(todo, g)
		}
	}
	return todo, nil
}

func set(csv string) map[string]bool {
	out := map[string]bool{}
	for _, v := range strings.Split(csv, ",") {
		if v = strings.ToLower(strings.TrimSpace(v)); v != "" {
			out[v] = true
		}
	}
	return out
}

func loadCache(path string) cacheFile {
	c := cacheFile{Schema: cacheSchema, Games: map[string]found{}, Products: map[string]ebay.Product{}}
	raw, err := os.ReadFile(path)
	if err != nil {
		return c
	}
	var onDisk cacheFile
	if json.Unmarshal(raw, &onDisk) != nil || onDisk.Schema != cacheSchema {
		return c
	}
	if onDisk.Games != nil {
		c.Games = onDisk.Games
	}
	if onDisk.Products != nil {
		c.Products = onDisk.Products
	}
	return c
}

func saveCache(path string, c cacheFile) error {
	raw, err := json.MarshalIndent(c, "", " ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// report prints coverage per platform, then every conflict, then (with -v)
// each entry's codes and the products that were turned down.
func report(w io.Writer, todo []catalog.Game, harvested map[string]found, codes map[string][]catalog.Barcode, conflicts []string, used int, verbose bool) {
	type tally struct{ asked, coded int }
	per := map[catalog.Platform]*tally{}
	for _, g := range todo {
		if _, ok := harvested[g.ID]; !ok {
			continue
		}
		if per[g.Platform] == nil {
			per[g.Platform] = &tally{}
		}
		per[g.Platform].asked++
		if len(codes[g.ID]) > 0 {
			per[g.Platform].coded++
		}
	}
	fmt.Fprintf(w, "%d Browse calls spent\n\n", used)
	for _, p := range catalog.Platforms {
		if t := per[p]; t != nil {
			fmt.Fprintf(w, "  %-10s %4d of %4d entries have a code (%.0f%%)\n", p, t.coded, t.asked, 100*float64(t.coded)/float64(t.asked))
		}
	}
	if len(conflicts) > 0 {
		fmt.Fprintf(w, "\n%d codes left out because more than one entry claims them:\n", len(conflicts))
		for _, c := range conflicts {
			fmt.Fprintln(w, "  ", c)
		}
	}
	if !verbose {
		return
	}
	fmt.Fprintln(w)
	ids := make([]string, 0, len(harvested))
	for id := range harvested {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		f := harvested[id]
		var cs []string
		for _, b := range codes[id] {
			c := b.Code
			if b.Variant != "" {
				c += " (" + string(b.Variant) + ")"
			}
			cs = append(cs, c)
		}
		if len(cs) == 0 {
			cs = []string{"—"}
		}
		fmt.Fprintf(w, "%-48s kept %3d  %s\n", id, f.Kept, strings.Join(cs, ", "))
		for _, r := range f.Rejected {
			fmt.Fprintln(w, "    turned down:", r)
		}
	}
}
