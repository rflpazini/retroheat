// Command collector runs one price-collection pass and rewrites the JSON the
// site serves. It is the program the scheduled GitHub Actions workflow runs.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/rflpazini/retroheat/internal/budget"
	"github.com/rflpazini/retroheat/internal/catalog"
	"github.com/rflpazini/retroheat/internal/fx"
	"github.com/rflpazini/retroheat/internal/mirror"
	"github.com/rflpazini/retroheat/internal/pipeline"
	"github.com/rflpazini/retroheat/internal/provider"
	"github.com/rflpazini/retroheat/internal/provider/ebay"
	"github.com/rflpazini/retroheat/internal/provider/fake"
	"github.com/rflpazini/retroheat/internal/provider/pricecharting"
)

// minSuccessRatio is the share of games that must price successfully for the
// run to count. Below it the data is too patchy to publish and the workflow
// should fail loudly instead of committing a half-empty board.
const minSuccessRatio = 0.5

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("collector", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		dataDir    = fs.String("data", "./data", "directory for generated JSON")
		catalogDir = fs.String("catalog", "./catalog", "directory holding the game catalog")
		useFake    = fs.Bool("fake", false, "generate deterministic sample data instead of calling an API")
		platforms  = fs.String("platforms", "", "comma-separated platforms to collect (default: all)")
		callBudget = fs.Int("budget", 2000, "maximum upstream API calls for this run (0 = unlimited)")
		backfill   = fs.Int("backfill", 60, "days of synthetic history to seed for newly tracked games (fake only)")
		audit      = fs.Bool("audit", false, "print per-listing classification decisions and exit")
		catOnly    = fs.Bool("catalog-only", false, "rewrite catalog.json from the YAML without pricing anything, then exit")
		rawDir     = fs.String("raw-dir", "", "write one compressed file with every listing the run saw, for replay (empty = off)")
		verbose    = fs.Bool("v", false, "verbose logging")
		timeout    = fs.Duration("timeout", 30*time.Minute, "overall run timeout")
	)
	if err := fs.Parse(args); err != nil {
		return 2
	}

	level := slog.LevelInfo
	if *verbose {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: level}))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()

	selected, err := parsePlatforms(*platforms)
	if err != nil {
		log.Error("invalid -platforms", slog.String("err", err.Error()))
		return 2
	}

	now := time.Now().UTC()
	if *catOnly {
		if err := pipeline.WriteCatalogOnly(*dataDir, *catalogDir, now); err != nil {
			log.Error("catalog rewrite failed", slog.String("err", err.Error()))
			return 1
		}
		log.Info("catalog.json rewritten", slog.String("data", *dataDir))
		return 0
	}
	p, err := selectProvider(*useFake, now)
	if err != nil {
		log.Error("no price provider available", slog.String("err", err.Error()))
		return 2
	}
	log.Info("collecting", slog.String("provider", p.Name()), slog.String("kind", p.Kind()))
	store := selectMirror()
	if store != nil {
		log.Info("mirroring points to supabase")
	}

	if *audit {
		if err := runAudit(ctx, p, *catalogDir, selected, stdout); err != nil {
			log.Error("audit failed", slog.String("err", err.Error()))
			return 1
		}
		return 0
	}

	limit := *callBudget
	if qr, ok := p.(quotaReader); ok {
		var proceed bool
		if limit, proceed = checkQuota(ctx, log, stdout, qr, *catalogDir, selected, limit); !proceed {
			return 0
		}
	}

	res, err := pipeline.Run(ctx, pipeline.Options{
		DataDir:      *dataDir,
		CatalogDir:   *catalogDir,
		Platforms:    selected,
		Provider:     p,
		Budget:       budget.New(limit),
		Now:          now,
		BackfillDays: *backfill,
		Log:          log,
		RawDir:       *rawDir,
		Mirror:       store,
		Counter:      counterOf(store),
		Library:      libraryOf(store),
		FX:           selectFX(*useFake),
	})
	if err != nil {
		log.Error("run failed", slog.String("err", err.Error()))
		return 1
	}

	log.Info("done",
		slog.Int("tracked", res.Tracked),
		slog.Int("ok", res.OK),
		slog.Int("stale", res.Stale),
		slog.Int("failed", res.Failed),
		slog.Int("weekly", res.Weekly),
		slog.Int("too_few_listings", res.Unpriced),
		slog.Int("widened", res.Widened),
		slog.Int("api_calls", res.APICalls),
	)

	// A shelf-only game carried on its weekly schedule is healthy, not failed.
	if res.Tracked > 0 && float64(res.OK+res.Weekly)/float64(res.Tracked) < minSuccessRatio {
		log.Error("too many games failed to price; not treating this run as healthy",
			slog.Int("ok", res.OK), slog.Int("tracked", res.Tracked))
		return 1
	}
	return 0
}

// quotaReader is a provider that can say how much of its daily allowance is
// left without spending any of it.
type quotaReader interface {
	Quota(context.Context) (ebay.Quota, error)
}

// checkQuota reads the allowance before the run spends it. Every tool on the
// keyset shares the daily calls, and a run that meets the limit halfway fails
// every game after it and then the health check, so the run is capped at what
// is left, and skipped when that could not price half the catalog: the boards
// keep their last prices and the next run after the reset collects. An
// unreadable quota is not a reason to stop collecting.
func checkQuota(ctx context.Context, log *slog.Logger, stdout io.Writer, qr quotaReader, catalogDir string, selected []catalog.Platform, limit int) (int, bool) {
	games, err := catalog.Load(catalogDir)
	if err != nil {
		// The pipeline reports a broken catalog properly.
		return limit, true
	}
	need := len(games)
	if len(selected) > 0 {
		need = 0
		for _, g := range games {
			if slices.Contains(selected, g.Platform) {
				need++
			}
		}
	}
	q, err := qr.Quota(ctx)
	if err != nil {
		log.Warn("could not read the API quota; collecting anyway", slog.String("err", err.Error()))
		return limit, true
	}
	allowed, proceed := planCalls(limit, q.Remaining, need)
	if !proceed {
		reset := q.Reset.UTC().Format(time.RFC3339)
		log.Warn("the API quota left cannot price half the catalog; skipping this run",
			slog.Int("remaining", q.Remaining), slog.Int("games", need), slog.String("reset", reset))
		if os.Getenv("GITHUB_ACTIONS") == "true" {
			fmt.Fprintf(stdout, "::warning title=eBay quota too low::%d of the %d daily calls are left and a full run needs %d; the boards keep their last prices until the allowance resets at %s.\n",
				q.Remaining, q.Limit, need, reset)
		}
		return 0, false
	}
	if allowed != limit {
		log.Info("capping the run at the API quota left", slog.Int("budget", allowed), slog.Int("games", need))
	}
	return allowed, true
}

// planCalls is the run's call budget given the configured one (0 = unlimited),
// the allowance left and one call per game; proceed is false when the run
// could not price the share of games a healthy run needs.
func planCalls(limit, remaining, need int) (allowed int, proceed bool) {
	allowed = limit
	if allowed == 0 || remaining < allowed {
		allowed = remaining
	}
	if allowed <= 0 || float64(min(allowed, need)) < minSuccessRatio*float64(need) {
		return 0, false
	}
	return allowed, true
}

func selectProvider(useFake bool, now time.Time) (provider.Provider, error) {
	if useFake {
		return fake.New(now), nil
	}
	if token := os.Getenv("PRICECHARTING_TOKEN"); token != "" {
		return pricecharting.New(token), nil
	}
	id, secret := os.Getenv("EBAY_CLIENT_ID"), os.Getenv("EBAY_CLIENT_SECRET")
	if id != "" && secret != "" {
		var opts []ebay.Option
		// EBAY_BASE_URL points the client at another host, in practice the
		// sandbox (https://api.sandbox.ebay.com) with a Sandbox keyset. Sandbox
		// listings are test data, so this is for exercising the pipeline end to
		// end, not for prices worth publishing.
		if base := os.Getenv("EBAY_BASE_URL"); base != "" {
			opts = append(opts, ebay.WithBaseURL(base))
		}
		return ebay.New(id, secret, opts...), nil
	}
	return nil, fmt.Errorf("set EBAY_CLIENT_ID and EBAY_CLIENT_SECRET, or pass -fake")
}

// sampleUSDBRL is the rate sample data converts with: round, so nobody
// mistakes it for a quote.
const sampleUSDBRL = 5.0

// selectFX picks where the dollar in reais comes from: the Banco Central's
// PTAX for a live run, a fixed rate for sample data, so -fake stays offline
// and deterministic.
func selectFX(useFake bool) fx.Source {
	if useFake {
		return fx.Fixed{USDBRL: sampleUSDBRL}
	}
	return fx.NewPTAX()
}

// selectMirror turns on the Supabase copy when the service role key is
// present. The scheduled workflow has it; a contributor's laptop usually does
// not, and then the run simply keeps one copy, as it always did.
func selectMirror() mirror.Writer {
	url, key := os.Getenv("SUPABASE_URL"), os.Getenv("SUPABASE_SERVICE_ROLE_KEY")
	if url == "" || key == "" {
		return nil
	}
	return mirror.NewSupabase(url, key)
}

// counterOf reads the shelf counts through the same store, when there is one;
// a nil store, or one that cannot count, leaves the last published figures.
func counterOf(w mirror.Writer) mirror.Counter {
	c, _ := w.(mirror.Counter)
	return c
}

// libraryOf reads the library games people keep through the same store,
// when it can; without one the shelved library games the last run carried
// stay.
func libraryOf(w mirror.Writer) pipeline.LibraryReader {
	l, _ := w.(pipeline.LibraryReader)
	return l
}

func parsePlatforms(s string) ([]catalog.Platform, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	var out []catalog.Platform
	for _, part := range strings.Split(s, ",") {
		p := catalog.Platform(strings.ToLower(strings.TrimSpace(part)))
		if !p.Valid() {
			return nil, fmt.Errorf("unknown platform %q", part)
		}
		out = append(out, p)
	}
	return out, nil
}

// runAudit prints how each live listing was bucketed, which is how catalog
// query hints get tuned.
func runAudit(ctx context.Context, p provider.Provider, catalogDir string, selected []catalog.Platform, stdout io.Writer) error {
	auditor, ok := p.(interface {
		Audit(context.Context, catalog.Game, io.Writer) error
	})
	if !ok {
		return fmt.Errorf("provider %q does not support -audit", p.Name())
	}
	games, err := catalog.Load(catalogDir)
	if err != nil {
		return err
	}
	if len(selected) > 0 {
		games = slices.DeleteFunc(games, func(g catalog.Game) bool {
			return !slices.Contains(selected, g.Platform)
		})
	}
	for _, g := range games {
		if err := auditor.Audit(ctx, g, stdout); err != nil {
			fmt.Fprintf(stdout, "%s: ERROR %v\n", g.ID, err)
		}
	}
	return nil
}
