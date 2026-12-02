package pipeline_test

import (
	"errors"
	"strings"

	"context"
	"encoding/json"
	"github.com/rflpazini/retroheat/internal/fx"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/rflpazini/retroheat/internal/catalog"
	"github.com/rflpazini/retroheat/internal/pipeline"
	"github.com/rflpazini/retroheat/internal/provider"
	"github.com/rflpazini/retroheat/internal/provider/fake"
	"github.com/rflpazini/retroheat/internal/snapshot"
)

// One game on the boards and one that is only there so a shelf can hold it.
const shelfOnlyYAML = `platform: ps3
games:
  - id: demons-souls-ps3
    title: "Demon's Souls"
    ebay: {query: "Demon's Souls PS3"}
  - id: uncharted-2-among-thieves-ps3
    title: "Uncharted 2: Among Thieves"
    shelf_only: true
    ebay: {query: "Uncharted 2 Among Thieves PS3"}
`

const shelfOnlyID = "uncharted-2-among-thieves-ps3"

func setupShelfOnly(t *testing.T) (dataDir, catalogDir string) {
	t.Helper()
	catalogDir = t.TempDir()
	if err := os.WriteFile(filepath.Join(catalogDir, "ps3.yaml"), []byte(shelfOnlyYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	return t.TempDir(), catalogDir
}

// recordingProvider prices every game the same way and remembers which games
// it was asked about, so a test can tell a priced game from a carried one.
type recordingProvider struct {
	mu    sync.Mutex
	asked []string
}

func (p *recordingProvider) Name() string     { return "recording" }
func (p *recordingProvider) Kind() string     { return provider.KindAsking }
func (p *recordingProvider) CostPerGame() int { return 1 }
func (p *recordingProvider) Quotes(_ context.Context, g catalog.Game) ([]provider.Quote, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.asked = append(p.asked, g.ID)
	return []provider.Quote{{Condition: "cib", MedianCents: 4000 + int64(len(p.asked)), SampleSize: 9}}, nil
}

func (p *recordingProvider) take() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := p.asked
	p.asked = nil
	return out
}

func readJSON(t *testing.T, path string, v any) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, v); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
}

func boardGame(t *testing.T, dataDir, id string) (snapshot.LatestGame, bool) {
	t.Helper()
	l, err := snapshot.ReadLatest(dataDir, catalog.PS3)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range l.Games {
		if g.ID == id {
			return g, true
		}
	}
	return snapshot.LatestGame{}, false
}

// A shelf-only game exists so a copy of it can be scanned, valued and
// exported. It must never compete for the momentum boards, which are the
// curated part of the site, but it must still have a price wherever a shelf
// reads one.
func TestShelfOnlyGameStaysOffTheTrendingBoards(t *testing.T) {
	t.Parallel()
	dataDir, catalogDir := setupShelfOnly(t)

	if _, err := runAt(t, dataDir, catalogDir, fake.New(runDay), runDay); err != nil {
		t.Fatal(err)
	}

	for _, board := range []string{"ps3", "all"} {
		tr, err := snapshot.ReadTrending(dataDir, board)
		if err != nil {
			t.Fatal(err)
		}
		if len(tr.Entries) == 0 {
			t.Fatalf("trending/%s.json is empty; the board game should rank from its backfilled history", board)
		}
		for _, e := range tr.Entries {
			if e.ID == shelfOnlyID {
				t.Errorf("shelf-only game ranked on trending/%s.json", board)
			}
		}
	}

	g, ok := boardGame(t, dataDir, shelfOnlyID)
	if !ok {
		t.Fatal("shelf-only game missing from latest/ps3.json; a shelf would show it unpriced")
	}
	if !g.ShelfOnly {
		t.Error("latest/ps3.json does not mark the game shelf_only")
	}
	if other, _ := boardGame(t, dataDir, "demons-souls-ps3"); other.ShelfOnly {
		t.Error("a board game is marked shelf_only")
	}

	var idx snapshot.PriceIndex
	readJSON(t, filepath.Join(dataDir, "prices.json"), &idx)
	if _, ok := idx.Games[shelfOnlyID]; !ok {
		t.Error("prices.json has no entry for the shelf-only game")
	}

	var cat snapshot.Catalog
	readJSON(t, filepath.Join(dataDir, "catalog.json"), &cat)
	i := slices.IndexFunc(cat.Games, func(c snapshot.CatalogGame) bool { return c.ID == shelfOnlyID })
	if i < 0 || !cat.Games[i].ShelfOnly {
		t.Error("catalog.json does not carry shelf_only, so search and the scanner cannot say the game is priced weekly")
	}
	if d := readGame(t, dataDir, shelfOnlyID); !d.ShelfOnly {
		t.Error("games/<id>.json does not carry shelf_only")
	}
}

// Two runs a day over the whole catalog is what the free quota is spent on.
// A shelf-only game costs one search a week: the runs in between carry its
// last price over without calling the provider, and that carried price is
// on schedule, not stale.
func TestShelfOnlyGameIsPricedOnceAWeek(t *testing.T) {
	t.Parallel()
	dataDir, catalogDir := setupShelfOnly(t)
	p := &recordingProvider{}

	run := func(at time.Time) []string {
		t.Helper()
		res, err := runAt(t, dataDir, catalogDir, p, at)
		if err != nil {
			t.Fatal(err)
		}
		if res.Tracked != 2 {
			t.Fatalf("Tracked = %d, want 2", res.Tracked)
		}
		return p.take()
	}

	if asked := run(runDay); !slices.Contains(asked, shelfOnlyID) {
		t.Fatalf("first run asked %v; a shelf-only game with no history is priced at once", asked)
	}
	first, _ := boardGame(t, dataDir, shelfOnlyID)

	for day := 1; day <= 6; day++ {
		at := runDay.AddDate(0, 0, day)
		asked := run(at)
		if slices.Contains(asked, shelfOnlyID) {
			t.Fatalf("day %d: the shelf-only game was priced again inside its week", day)
		}
		if !slices.Contains(asked, "demons-souls-ps3") {
			t.Fatalf("day %d: the board game was not priced", day)
		}
		g, ok := boardGame(t, dataDir, shelfOnlyID)
		if !ok {
			t.Fatalf("day %d: the shelf-only game left the board between its weekly prices", day)
		}
		if g.Stale {
			t.Errorf("day %d: a price carried on schedule is marked stale", day)
		}
		if g.AsOf != first.AsOf || g.Prices.CIB == nil || g.Prices.CIB.MedianCents != first.Prices.CIB.MedianCents {
			t.Errorf("day %d: carried entry changed: as_of %s cib %+v, want as_of %s cib %+v", day, g.AsOf, g.Prices.CIB, first.AsOf, first.Prices.CIB)
		}
	}

	var meta snapshot.Meta
	readJSON(t, filepath.Join(dataDir, "meta.json"), &meta)
	if meta.Counts.Weekly != 1 {
		t.Errorf("meta counts weekly = %d, want 1 carried on schedule", meta.Counts.Weekly)
	}

	if asked := run(runDay.AddDate(0, 0, 7)); !slices.Contains(asked, shelfOnlyID) {
		t.Fatalf("a week later the shelf-only game was not priced again (asked %v)", asked)
	}
	if g, _ := boardGame(t, dataDir, shelfOnlyID); g.AsOf == first.AsOf {
		t.Error("the weekly price did not replace the carried one")
	}
}

// Carrying needs something to carry. A game whose week is not up but which
// has no entry on the board (a board rebuilt, a partial run's leftovers) is
// priced now rather than vanishing from every shelf for days.
func TestShelfOnlyGameWithNothingToCarryIsPricedOffSchedule(t *testing.T) {
	t.Parallel()
	dataDir, catalogDir := setupShelfOnly(t)
	p := &recordingProvider{}

	if _, err := runAt(t, dataDir, catalogDir, p, runDay); err != nil {
		t.Fatal(err)
	}
	p.take()
	if err := os.Remove(filepath.Join(dataDir, "latest", "ps3.json")); err != nil {
		t.Fatal(err)
	}

	if _, err := runAt(t, dataDir, catalogDir, p, runDay.AddDate(0, 0, 2)); err != nil {
		t.Fatal(err)
	}
	if asked := p.take(); !slices.Contains(asked, shelfOnlyID) {
		t.Errorf("asked %v; with nothing on the board to carry, the shelf-only game must be priced", asked)
	}
	if _, ok := boardGame(t, dataDir, shelfOnlyID); !ok {
		t.Error("the shelf-only game is missing from the rebuilt board")
	}
}

// The scrape job commits whatever changed. A shelf-only game priced in the
// morning run is carried by the evening run, and the carry must write the
// same bytes, or every evening would commit a diff.
func TestShelfOnlyCarryRewritesNothingTheSameDay(t *testing.T) {
	t.Parallel()
	dataDir, catalogDir := setupShelfOnly(t)

	if _, err := runAt(t, dataDir, catalogDir, fake.New(runDay), runDay); err != nil {
		t.Fatal(err)
	}
	before := snapshotTree(t, dataDir)
	if _, err := runAt(t, dataDir, catalogDir, fake.New(runDay), runDay.Add(12*time.Hour)); err != nil {
		t.Fatal(err)
	}
	after := snapshotTree(t, dataDir)
	for path, body := range before {
		if path == "meta.json" {
			continue
		}
		if after[path] != body {
			t.Errorf("%s changed on the evening run", path)
		}
	}
}

func TestCatalogAcceptsShelfOnly(t *testing.T) {
	t.Parallel()
	_, catalogDir := setupShelfOnly(t)
	games, err := catalog.Load(catalogDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.Validate(games); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(games, func(g catalog.Game) bool { return g.ID == shelfOnlyID })
	if i < 0 || !games[i].ShelfOnly {
		t.Fatal("shelf_only: true did not load")
	}
}

func runAt(t *testing.T, dataDir, catalogDir string, p provider.Provider, at time.Time) (pipeline.Result, error) {
	t.Helper()
	o := opts(dataDir, catalogDir, p)
	o.Now = at
	return pipeline.Run(context.Background(), o)
}

type brokenRate struct{}

func (brokenRate) Latest(context.Context, time.Time) (fx.Rate, error) {
	return fx.Rate{}, errors.New("ptax: HTTP 503")
}

func readMeta(t *testing.T, dataDir string) snapshot.Meta {
	t.Helper()
	m, err := snapshot.ReadMeta(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// The rate is read once a run and written where every page already looks.
// When the source is down, or a run has none (a laptop), the rate the site
// has stands: a shelf in reais must not fall back to dollars for a day
// because a government API had a bad morning.
func TestRunPublishesTheDollarRateAndKeepsItThroughAnOutage(t *testing.T) {
	t.Parallel()
	dataDir, catalogDir := setup(t)
	ctx := context.Background()

	o := opts(dataDir, catalogDir, fake.New(runDay))
	o.FX = fx.Fixed{USDBRL: 5.4}
	if _, err := pipeline.Run(ctx, o); err != nil {
		t.Fatal(err)
	}
	want := fx.Rate{USDBRL: 5.4, Date: "2026-09-01", Source: "fixed rate (sample data)"}
	if got := readMeta(t, dataDir).FX; got == nil || *got != want {
		t.Fatalf("meta fx = %+v, want %+v", got, want)
	}

	o = opts(dataDir, catalogDir, fake.New(runDay))
	o.Now = runDay.AddDate(0, 0, 1)
	o.FX = brokenRate{}
	if _, err := pipeline.Run(ctx, o); err != nil {
		t.Fatalf("a failed rate read must not fail the run: %v", err)
	}
	if got := readMeta(t, dataDir).FX; got == nil || *got != want {
		t.Errorf("after an outage meta fx = %+v, want yesterday's %+v", got, want)
	}

	o = opts(dataDir, catalogDir, fake.New(runDay))
	o.Now = runDay.AddDate(0, 0, 2)
	if _, err := pipeline.Run(ctx, o); err != nil {
		t.Fatal(err)
	}
	if got := readMeta(t, dataDir).FX; got == nil || *got != want {
		t.Errorf("a run without a source dropped the rate: %+v", got)
	}
}

func TestRunWithNoRateEverPublishesNone(t *testing.T) {
	t.Parallel()
	dataDir, catalogDir := setup(t)
	if _, err := pipeline.Run(context.Background(), opts(dataDir, catalogDir, fake.New(runDay))); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dataDir, "meta.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), `"fx"`) {
		t.Errorf("meta.json names a rate nobody read: %s", data)
	}
}
