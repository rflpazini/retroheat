// Package pipeline runs one collection pass: price every tracked game, extend
// its history, and rewrite the JSON the site serves. A single game failing
// must never cost the whole run, so failures fall back to the last known price
// and are reported as stale.
package pipeline

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"path/filepath"
	"slices"
	"time"

	"github.com/rflpazini/retroheat/internal/budget"
	"github.com/rflpazini/retroheat/internal/catalog"
	"github.com/rflpazini/retroheat/internal/classify"
	"github.com/rflpazini/retroheat/internal/fx"
	"github.com/rflpazini/retroheat/internal/history"
	"github.com/rflpazini/retroheat/internal/mirror"
	"github.com/rflpazini/retroheat/internal/provider"
	"github.com/rflpazini/retroheat/internal/rawarchive"
	"github.com/rflpazini/retroheat/internal/scanned"
	"github.com/rflpazini/retroheat/internal/snapshot"
	"github.com/rflpazini/retroheat/internal/trending"
)

const (
	PlatformBoardSize = 25
	GlobalBoardSize   = 20
	// ShelfOnlyEveryDays is how often a shelf-only game is priced. Its
	// price is a shelf's estimate, not a market to watch, and a week keeps
	// a few hundred such games inside the free quota the boards rely on.
	ShelfOnlyEveryDays = 7
)

type Options struct {
	DataDir      string
	CatalogDir   string
	Platforms    []catalog.Platform
	Provider     provider.Provider
	Budget       *budget.Budget
	Now          time.Time
	BackfillDays int
	Audit        io.Writer
	Log          *slog.Logger
	// RawDir, when set and the provider exposes its listings, receives one
	// compressed file with everything the run saw, so a later classifier can
	// be replayed over the same market instead of wiping history.
	RawDir string
	// Mirror, when set, receives each run's points and summary as a second
	// copy of the history. It is a copy, never the source: a failure is
	// logged and the run still succeeds.
	Mirror mirror.Writer
	// Counter, when set, says how many people keep and want each game, for
	// the game files. A signal, never the run's purpose: without one, or when
	// the read fails, the figures the last run published stand.
	Counter mirror.Counter
	// FX, when set, is read once per run for the dollar in reais. Like the
	// shelf counts it is a convenience: a failed read keeps the rate the
	// last run published, and never costs the run its prices.
	FX fx.Source
	// Library, when set with Counter, names the library games people keep,
	// which are then priced weekly beside the catalog. Without it the ones
	// the last run carried stay.
	Library LibraryReader
}

type Result struct {
	Tracked int
	OK      int
	Stale   int
	// Failed counts every game left unpriced; Unpriced is the part of it
	// whose searches worked but found too few usable listings.
	Failed   int
	Unpriced int
	// Widened counts the games that needed a second, wider search.
	Widened int
	// Weekly counts the shelf-only games carried over because their week
	// was not up: no call spent, and not stale.
	Weekly   int
	APICalls int
}

// backfiller is implemented by providers that can invent a plausible history,
// which is what makes a fresh checkout render charts immediately.
type backfiller interface {
	Backfill(g catalog.Game, days int, asOf time.Time) []history.Point
}

func Run(ctx context.Context, o Options) (Result, error) {
	log := o.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}

	games, err := loadGames(o.CatalogDir, o.DataDir)
	if err != nil {
		return Result{}, err
	}
	// Read once, before pricing: who keeps a library game decides whether
	// it is priced, and the same rows fill the game files at the end.
	counts, counted := readCounts(ctx, o.Counter, log)
	games = withHeld(ctx, games, counts, counted, o.Library, o.DataDir, log)
	anns, err := catalog.LoadAnnotations(filepath.Join(o.CatalogDir, catalog.AnnotationsFile), games)
	if err != nil {
		return Result{}, err
	}
	latestAnn := catalog.Latest(anns)

	// A run limited to some platforms must not shrink the site: the global
	// board keeps the other platforms' entries, meta keeps listing every
	// platform that has a board on disk, and catalog.json keeps every game,
	// since the search palette and the game pages read it.
	allGames := games
	allPlatforms := platformsOf(games)
	if len(o.Platforms) > 0 {
		games = slices.DeleteFunc(slices.Clone(games), func(g catalog.Game) bool {
			return !slices.Contains(o.Platforms, g.Platform)
		})
	}
	platforms := platformsOf(games)
	partial := len(platforms) < len(allPlatforms)

	previous := map[catalog.Platform]snapshot.Latest{}
	for _, p := range platforms {
		prev, err := snapshot.ReadLatest(o.DataDir, p)
		if err != nil {
			return Result{}, err
		}
		previous[p] = prev
	}

	historyDir := filepath.Join(o.DataDir, "history")
	generatedAt := o.Now.UTC().Format(time.RFC3339)
	today := o.Now.UTC().Format(time.DateOnly)

	res := Result{Tracked: len(games)}
	boards := map[catalog.Platform][]snapshot.LatestGame{}
	var allEntries []trending.Entry

	// Once the provider reports rate limiting, every remaining call would fail
	// the same way while still spending quota, so the run stops pricing and
	// carries the rest over as stale.
	rateLimited := false

	var raw *rawarchive.Run
	if lp, ok := o.Provider.(provider.ListingProvider); ok && o.RawDir != "" {
		raw = &rawarchive.Run{Schema: rawarchive.Schema, GeneratedAt: generatedAt, Source: lp.Name(), SeriesVersion: classify.SeriesVersion}
	}
	var mirrored []mirror.Row

	// Which shelf-only games rest this run is settled before any call, so
	// the reserve each search keeps for later games counts only the games
	// that will actually be priced.
	resting := make([]bool, len(games))
	toPrice := 0
	for i, g := range games {
		if g.ShelfOnly {
			r, err := restsThisRun(historyDir, g.ID, o.Now)
			if err != nil {
				return Result{}, err
			}
			// Carrying needs something to carry; without a board entry the
			// game is priced now rather than missing from shelves all week.
			if _, ok := carryOver(previous[g.Platform], g.ID); r && ok {
				resting[i] = true
				continue
			}
		}
		toPrice++
	}

	for i, g := range games {
		if resting[i] {
			carried, _ := carryOver(previous[g.Platform], g.ID)
			carried.Stale = false
			carried.ShelfOnly = true
			boards[g.Platform] = append(boards[g.Platform], carried)
			res.Weekly++
			continue
		}
		toPrice--
		var (
			quotes  []provider.Quote
			widened bool
			err     error
		)
		if rateLimited {
			err = provider.ErrRateLimited
			raw.Record(g.ID, "", nil, err)
		} else {
			reserve := toPrice * o.Provider.CostPerGame()
			if quotes, widened, err = priceOne(ctx, o, g, raw, reserve); errors.Is(err, provider.ErrRateLimited) {
				log.Error("provider rate limited; not calling it again this run", slog.String("game", g.ID))
				rateLimited = true
			}
		}
		if widened {
			res.Widened++
		}
		if err != nil {
			// Too few listings is the market, not a fault: thin games are
			// expected and say why at info level, so a real failure (a
			// search that errored) still stands out as a warning.
			if errors.Is(err, provider.ErrNoData) {
				log.Info("too few listings to price", slog.String("game", g.ID), slog.String("why", err.Error()))
				res.Unpriced++
			} else {
				log.Warn("pricing failed", slog.String("game", g.ID), slog.String("err", err.Error()))
			}
			res.Failed++
			if carried, ok := carryOver(previous[g.Platform], g.ID); ok {
				carried.Stale = true
				carried.ShelfOnly = g.ShelfOnly
				boards[g.Platform] = append(boards[g.Platform], carried)
				res.Stale++
			}
			continue
		}

		hf, err := history.Read(historyDir, g.ID)
		if err != nil {
			return Result{}, err
		}
		if len(hf.Points) == 0 && o.BackfillDays > 0 {
			if bf, ok := o.Provider.(backfiller); ok {
				hf.Points = bf.Backfill(g, o.BackfillDays, o.Now.UTC())
				// Synthetic history stands in for today's rules, so it
				// belongs to the current series or the boards it exists
				// to populate would stay empty.
				for i := range hf.Points {
					hf.Points[i].V = classify.SeriesVersion
				}
			}
		}
		point := PointFrom(quotes, today, classify.SeriesVersion)
		history.Upsert(hf, point)
		if o.Mirror != nil {
			mirrored = append(mirrored, mirror.RowFrom(g.ID, point))
		}
		history.Rollup(hf, o.Now.UTC(), history.DailyWindow)
		if err := history.Write(historyDir, hf); err != nil {
			return Result{}, err
		}

		board := snapshot.LatestGame{
			ID:        g.ID,
			Title:     g.Title,
			Region:    g.Region,
			Variant:   g.Variant,
			Prices:    pricesFrom(quotes),
			AsOf:      today,
			ShelfOnly: g.ShelfOnly,
		}
		if m, ok := trending.Measure(hf.Points, o.Now.UTC()); ok {
			board.Pct1d, board.Pct7d, board.Pct30d = m.Pct1d, m.Pct7d, m.Pct30d
		}
		board.Sparks = snapshot.Sparks{
			Loose: trending.SparkFor(hf.Points, classify.Loose),
			CIB:   trending.SparkFor(hf.Points, classify.CIB),
			New:   trending.SparkFor(hf.Points, classify.New),
		}
		boards[g.Platform] = append(boards[g.Platform], board)
		res.OK++

		// The boards rank the curated catalog; a game kept for shelves
		// would crowd it with moves nobody collects for.
		if g.ShelfOnly {
			continue
		}
		if e, ok := trending.Compute(trending.Input{
			ID: g.ID, Title: g.Title, Platform: g.Platform, Points: hf.Points,
		}, o.Now.UTC()); ok {
			if a, has := latestAnn[g.ID]; has {
				ann := a
				e.Annotation = &ann
			}
			allEntries = append(allEntries, e)
		}
	}

	if raw != nil {
		path := filepath.Join(o.RawDir, rawarchive.FileName(o.Now))
		if err := rawarchive.Write(path, raw); err != nil {
			// The archive is the second-tier backup behind git history. A
			// failure to write it must not cost the run its prices; the upload
			// step notices the missing file and warns.
			log.Error("raw archive not written", slog.String("path", path), slog.String("err", err.Error()))
		} else {
			log.Info("raw archive written", slog.String("path", path), slog.Int("games", len(raw.Games)))
		}
	}

	for _, p := range platforms {
		if err := snapshot.WriteLatest(o.DataDir, snapshot.Latest{
			Platform:  p,
			AsOf:      today,
			Source:    o.Provider.Name(),
			PriceKind: o.Provider.Kind(),
			Games:     boards[p],
		}); err != nil {
			return Result{}, err
		}

		var forPlatform []trending.Entry
		for _, e := range allEntries {
			if e.Platform == p {
				forPlatform = append(forPlatform, e)
			}
		}
		if err := snapshot.WriteTrending(o.DataDir, snapshot.Trending{
			Board:   string(p),
			AsOf:    today,
			Entries: trending.Rank(forPlatform, PlatformBoardSize),
		}); err != nil {
			return Result{}, err
		}
	}

	globalEntries := allEntries
	if partial {
		prev, err := snapshot.ReadTrending(o.DataDir, "all")
		if err != nil {
			return Result{}, err
		}
		for _, e := range prev.Entries {
			if !slices.Contains(platforms, e.Platform) {
				globalEntries = append(globalEntries, e)
			}
		}
	}
	if err := snapshot.WriteTrending(o.DataDir, snapshot.Trending{
		Board:   "all",
		AsOf:    today,
		Entries: trending.Rank(globalEntries, GlobalBoardSize),
	}); err != nil {
		return Result{}, err
	}

	// The index and the per-platform counts describe every board on disk,
	// including the ones a partial run did not touch.
	onDisk, err := boardsOnDisk(o.DataDir, allPlatforms)
	if err != nil {
		return Result{}, err
	}
	if err := snapshot.WritePrices(o.DataDir, snapshot.PriceIndexFrom(today, onDisk)); err != nil {
		return Result{}, err
	}

	res.APICalls = o.Budget.Used()
	meta := snapshot.Meta{
		GeneratedAt:   generatedAt,
		Source:        o.Provider.Name(),
		PriceKind:     o.Provider.Kind(),
		SeriesVersion: classify.SeriesVersion,
		Counts:        snapshot.Counts{Tracked: res.Tracked, OK: res.OK, Stale: res.Stale, Failed: res.Failed, Weekly: res.Weekly, PerPlatform: countsOf(onDisk)},
		APICallsUsed:  res.APICalls,
		Platforms:     allPlatforms,
		FX:            currentRate(ctx, o, log),
	}
	if err := snapshot.WriteMeta(o.DataDir, meta); err != nil {
		return Result{}, err
	}
	if o.Mirror != nil {
		if err := o.Mirror.UpsertPoints(ctx, mirrored); err != nil {
			log.Error("mirror not updated", slog.String("err", err.Error()))
		} else if err := o.Mirror.RecordRun(ctx, meta); err != nil {
			log.Error("mirror run summary not recorded", slog.String("err", err.Error()))
		} else {
			log.Info("mirrored", slog.Int("points", len(mirrored)))
		}
	}
	if err := writeCatalogFiles(o.DataDir, today, allGames, latestAnn, shelfFrom(counts, counted, o.DataDir)); err != nil {
		return Result{}, err
	}
	return res, nil
}

// currentRate is today's dollar in reais, or the last one published when the
// source fails or there is none.
func currentRate(ctx context.Context, o Options, log *slog.Logger) *fx.Rate {
	if o.FX != nil {
		r, err := o.FX.Latest(ctx, o.Now)
		if err == nil {
			return &r
		}
		log.Error("dollar rate not read; keeping the last published", slog.String("err", err.Error()))
	}
	prev, err := snapshot.ReadMeta(o.DataDir)
	if err != nil {
		log.Error("previous meta unreadable; publishing no dollar rate", slog.String("err", err.Error()))
		return nil
	}
	return prev.FX
}

// shelfLookup answers what games/<id>.json should say about the shelves a
// game sits on; nil means nothing.
type shelfLookup func(id string) *snapshot.ShelfCount

// carriedShelf keeps whatever the last run published. A run that cannot
// count (a laptop without the service key, a failed read) must not strip
// eight hundred files of a figure it merely could not refresh.
func carriedShelf(dataDir string) shelfLookup {
	return func(id string) *snapshot.ShelfCount {
		g, err := snapshot.ReadGame(dataDir, id)
		if err != nil {
			return nil
		}
		return g.Shelf
	}
}

// readCounts asks the accounts how many people keep and want each game.
// counted is false when there is no one to ask or the read failed; the run
// then keeps what the last counted run published.
func readCounts(ctx context.Context, c mirror.Counter, log *slog.Logger) (rows []mirror.ShelfCount, counted bool) {
	if c == nil {
		return nil, false
	}
	rows, err := c.ShelfCounts(ctx)
	if err != nil {
		log.Error("shelf counts not read; keeping the last published", slog.String("err", err.Error()))
		return nil, false
	}
	return rows, true
}

// shelfFrom applies the publication floor to the counts; a game the view
// does not name has nobody. Without counts, the last published stand.
func shelfFrom(rows []mirror.ShelfCount, counted bool, dataDir string) shelfLookup {
	if !counted {
		return carriedShelf(dataDir)
	}
	counts := make(map[string]*snapshot.ShelfCount, len(rows))
	for _, r := range rows {
		counts[r.GameID] = snapshot.ShelfOf(r.Owned, r.Saved)
	}
	return func(id string) *snapshot.ShelfCount { return counts[id] }
}

func boardsOnDisk(dataDir string, platforms []catalog.Platform) ([]snapshot.Latest, error) {
	out := make([]snapshot.Latest, 0, len(platforms))
	for _, p := range platforms {
		l, err := snapshot.ReadLatest(dataDir, p)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, nil
}

func countsOf(boards []snapshot.Latest) map[catalog.Platform]int {
	out := make(map[catalog.Platform]int, len(boards))
	for _, b := range boards {
		out[b.Platform] = len(b.Games)
	}
	return out
}

// writeCatalogFiles rewrites catalog.json, barcodes.json and every
// games/<id>.json.
func writeCatalogFiles(dataDir, asOf string, games []catalog.Game, anns map[string]catalog.Annotation, shelf shelfLookup) error {
	if err := snapshot.WriteCatalog(dataDir, snapshot.Catalog{AsOf: asOf, Games: catalogEntries(games)}); err != nil {
		return err
	}
	if err := snapshot.WriteBarcodes(dataDir, snapshot.BarcodesFrom(asOf, games)); err != nil {
		return err
	}
	for _, g := range gameDetails(games, anns, shelf) {
		if err := snapshot.WriteGame(dataDir, g); err != nil {
			return err
		}
	}
	return nil
}

// priceOne prices a game and, when archiving, records exactly one entry for
// it: the listings it saw, or the error that kept it from seeing any. reserve
// is what the games still to come need from the budget; the wider second
// search only spends what lies beyond it, so a thin game early in the run
// never costs a later game its only search.
func priceOne(ctx context.Context, o Options, g catalog.Game, raw *rawarchive.Run, reserve int) (quotes []provider.Quote, widened bool, err error) {
	cost := o.Provider.CostPerGame()
	if !o.Budget.Allow(cost) {
		err := fmt.Errorf("api budget exhausted")
		raw.Record(g.ID, "", nil, err)
		return nil, false, err
	}
	lp, ok := o.Provider.(provider.ListingProvider)
	if !ok {
		quotes, err := nonEmpty(o.Provider.Quotes(ctx, g))
		return quotes, false, err
	}
	sample, err := lp.Listings(ctx, g)
	if err != nil {
		raw.Record(g.ID, "", nil, err)
		return nil, false, err
	}
	quotes, err = nonEmpty(lp.QuotesFromListings(g, sample.Listings))
	if wp, ok := lp.(provider.WideningProvider); ok && errors.Is(err, provider.ErrNoData) &&
		wp.HasWideSearch(g) && o.Budget.AllowBeyond(cost, reserve) {
		wide, werr := wp.WideListings(ctx, g)
		switch {
		case errors.Is(werr, provider.ErrRateLimited):
			// Every later call would fail the same way; the run must know.
			err = werr
		case werr != nil:
			// The first search's verdict stands.
		default:
			sample = sample.Merge(wide)
			widened = true
			quotes, err = nonEmpty(lp.QuotesFromListings(g, sample.Listings))
			if err != nil {
				err = fmt.Errorf("%w, after the wider search %q", err, wide.Query)
			}
		}
	}
	raw.RecordSample(g.ID, sample)
	return quotes, widened, err
}

// restsThisRun reports whether a shelf-only game was priced too recently to
// be priced again: its last point is younger than ShelfOnlyEveryDays. A
// missed run costs nothing, since the next one finds the game due.
func restsThisRun(historyDir, id string, now time.Time) (bool, error) {
	hf, err := history.Read(historyDir, id)
	if err != nil {
		return false, err
	}
	if len(hf.Points) == 0 {
		return false, nil
	}
	last, err := time.Parse(time.DateOnly, hf.Points[len(hf.Points)-1].Date)
	if err != nil {
		return false, nil
	}
	today, _ := time.Parse(time.DateOnly, now.UTC().Format(time.DateOnly))
	return today.Sub(last) < ShelfOnlyEveryDays*24*time.Hour, nil
}

func nonEmpty(quotes []provider.Quote, err error) ([]provider.Quote, error) {
	if err != nil {
		return nil, err
	}
	if len(quotes) == 0 {
		return nil, provider.ErrNoData
	}
	return quotes, nil
}

// PointFrom folds one run's quotes into the day's history point, stamped with
// the classifier version that produced them. Replay uses it too, so a point
// rebuilt from archived listings is built the same way as a live one.
func PointFrom(quotes []provider.Quote, date string, version int) history.Point {
	p := history.Point{Date: date, Res: history.ResDaily, V: version}
	for _, q := range quotes {
		cents := q.MedianCents
		switch q.Condition {
		case classify.Loose:
			p.Loose, p.NL = &cents, q.SampleSize
		case classify.CIB:
			p.CIB, p.NC = &cents, q.SampleSize
		case classify.New:
			p.New, p.NN = &cents, q.SampleSize
		}
	}
	return p
}

func pricesFrom(quotes []provider.Quote) snapshot.Prices {
	var out snapshot.Prices
	for _, q := range quotes {
		price := &snapshot.Price{
			MedianCents: q.MedianCents,
			ModeCents:   q.ModeCents,
			Q1Cents:     q.Q1Cents,
			Q3Cents:     q.Q3Cents,
			N:           q.SampleSize,
		}
		switch q.Condition {
		case classify.Loose:
			out.Loose = price
		case classify.CIB:
			out.CIB = price
		case classify.New:
			out.New = price
		}
	}
	return out
}

func carryOver(prev snapshot.Latest, id string) (snapshot.LatestGame, bool) {
	for _, g := range prev.Games {
		if g.ID == id {
			return g, true
		}
	}
	return snapshot.LatestGame{}, false
}

func platformsOf(games []catalog.Game) []catalog.Platform {
	var out []catalog.Platform
	for _, p := range catalog.Platforms {
		if slices.ContainsFunc(games, func(g catalog.Game) bool { return g.Platform == p }) {
			out = append(out, p)
		}
	}
	return out
}

// WriteCatalogOnly rewrites catalog.json from the YAML without pricing
// anything, for when only the editorial layer changed and a full run would
// spend the day's API budget to republish a paragraph.
func WriteCatalogOnly(dataDir, catalogDir string, now time.Time) error {
	games, err := loadGames(catalogDir, dataDir)
	if err != nil {
		return err
	}
	// No shelves are seen here: the library games the last run carried stay.
	games = withHeld(context.Background(), games, nil, false, nil, dataDir, slog.New(slog.DiscardHandler))
	anns, err := catalog.LoadAnnotations(filepath.Join(catalogDir, catalog.AnnotationsFile), games)
	if err != nil {
		return err
	}
	today := now.UTC().Format(time.DateOnly)
	if err := writeCatalogFiles(dataDir, today, games, catalog.Latest(anns), carriedShelf(dataDir)); err != nil {
		return err
	}
	// The price index is derived from the boards already on disk, so it can
	// be rebuilt here too, without spending a call.
	onDisk, err := boardsOnDisk(dataDir, platformsOf(games))
	if err != nil {
		return err
	}
	return snapshot.WritePrices(dataDir, snapshot.PriceIndexFrom(today, onDisk))
}

// loadGames is the curated catalog plus the games and codes the scan job
// found (data/scanned.json), validated together. The curated catalog wins
// any disagreement, so the store can never make a valid catalog invalid.
func loadGames(catalogDir, dataDir string) ([]catalog.Game, error) {
	games, err := catalog.Load(catalogDir)
	if err != nil {
		return nil, err
	}
	if err := catalog.Validate(games); err != nil {
		return nil, fmt.Errorf("catalog validation failed: %w", err)
	}
	store, err := scanned.Read(dataDir)
	if err != nil {
		return nil, err
	}
	games = scanned.Merge(games, store)
	if err := catalog.Validate(games); err != nil {
		return nil, fmt.Errorf("%s does not fit the catalog: %w", scanned.FileName, err)
	}
	return games, nil
}

func catalogEntries(games []catalog.Game) []snapshot.CatalogGame {
	out := make([]snapshot.CatalogGame, 0, len(games))
	for _, g := range games {
		entry := snapshot.CatalogGame{
			ID:        g.ID,
			Title:     g.Title,
			Platform:  g.Platform,
			Region:    g.Region,
			Variant:   g.Variant,
			IGDBID:    g.IGDBID,
			ShelfOnly: g.ShelfOnly,
		}
		if g.Info != nil {
			entry.Info = &snapshot.CatalogInfo{
				Developer: g.Info.Developer, Publisher: g.Info.Publisher, Year: g.Info.Year,
				Genre: g.Info.Genre, CoverURL: g.Info.CoverURL,
			}
		}
		out = append(out, entry)
	}
	return out
}

func gameDetails(games []catalog.Game, anns map[string]catalog.Annotation, shelf shelfLookup) []snapshot.GameDetail {
	out := make([]snapshot.GameDetail, 0, len(games))
	for _, g := range games {
		d := snapshot.GameDetail{
			ID:        g.ID,
			Title:     g.Title,
			Platform:  g.Platform,
			Region:    g.Region,
			Variant:   g.Variant,
			IGDBID:    g.IGDBID,
			EbayURL:   "https://www.ebay.com/sch/i.html?_nkw=" + url.QueryEscape(g.Ebay.Query),
			Info:      g.Info,
			Shelf:     shelf(g.ID),
			ShelfOnly: g.ShelfOnly,
		}
		if a, ok := anns[g.ID]; ok {
			ann := a
			d.Annotation = &ann
		}
		out = append(out, d)
	}
	return out
}
