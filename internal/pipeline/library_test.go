package pipeline_test

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rflpazini/retroheat/internal/budget"
	"github.com/rflpazini/retroheat/internal/catalog"
	"github.com/rflpazini/retroheat/internal/library"
	"github.com/rflpazini/retroheat/internal/mirror"
	"github.com/rflpazini/retroheat/internal/pipeline"
	"github.com/rflpazini/retroheat/internal/provider"
	"github.com/rflpazini/retroheat/internal/snapshot"
)

// The catalog lists no code (the loader refuses one), so any code in the
// output came from somewhere it must not.
const libraryCatalog = `platform: ps2
games:
  - id: silent-hill-2-ps2
    title: "Silent Hill 2"
    ebay: {query: "Silent Hill 2 PS2"}
`

// shelfLibrary stands in for library_games.
type shelfLibrary struct {
	rows  []library.GameRow
	err   error
	asked [][]string
}

func (l *shelfLibrary) LibraryGames(_ context.Context, ids []string) ([]library.GameRow, error) {
	l.asked = append(l.asked, slices.Clone(ids))
	return l.rows, l.err
}

// pricingRecorder prices everything and remembers what it was asked.
type pricingRecorder struct {
	mu    sync.Mutex
	games []catalog.Game
}

func (*pricingRecorder) Name() string     { return "recording" }
func (*pricingRecorder) Kind() string     { return provider.KindAsking }
func (*pricingRecorder) CostPerGame() int { return 1 }
func (p *pricingRecorder) Quotes(_ context.Context, g catalog.Game) ([]provider.Quote, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.games = append(p.games, g)
	return []provider.Quote{{Condition: "cib", MedianCents: 4000, SampleSize: 9}}, nil
}

func (p *pricingRecorder) asked(id string) (catalog.Game, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, g := range p.games {
		if g.ID == id {
			return g, true
		}
	}
	return catalog.Game{}, false
}

func intp(v int) *int { return &v }

func libraryRun(t *testing.T) (pipeline.Options, *pricingRecorder, *shelfLibrary) {
	t.Helper()
	catalogDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(catalogDir, "ps2.yaml"), []byte(libraryCatalog), 0o600); err != nil {
		t.Fatal(err)
	}
	p := &pricingRecorder{}
	lib := &shelfLibrary{rows: []library.GameRow{
		{ID: "okage-shadow-king-ps2", Title: "Okage: Shadow King", Platform: catalog.PS2, Year: intp(2001)},
		// A platform the catalog does not have: never priced.
		{ID: "halo-2-xbox", Title: "Halo 2", Platform: "xbox"},
	}}
	return pipeline.Options{
		DataDir:    t.TempDir(),
		CatalogDir: catalogDir,
		Provider:   p,
		Budget:     budget.New(0),
		Now:        runDay,
		Counter: &countingShelf{rows: []mirror.ShelfCount{
			{GameID: "okage-shadow-king-ps2", Owned: 1},
			{GameID: "halo-2-xbox", Saved: 1},
			{GameID: "silent-hill-2-ps2", Owned: 3},
			{GameID: "sold-off-ps2"},
		}},
		Library: lib,
	}, p, lib
}

func catalogEntry(t *testing.T, dataDir, id string) (snapshot.CatalogGame, bool) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dataDir, "catalog.json"))
	if err != nil {
		t.Fatal(err)
	}
	var c snapshot.Catalog
	if err := json.Unmarshal(data, &c); err != nil {
		t.Fatal(err)
	}
	for _, g := range c.Games {
		if g.ID == id {
			return g, true
		}
	}
	return snapshot.CatalogGame{}, false
}

// A library game someone keeps is priced like a shelf-only game, by the
// keyword query cmd/scans builds and never by a barcode, and catalog.json
// names it; the library is asked only about held games the catalog lacks.
func TestALibraryGameOnAShelfIsPricedByKeyword(t *testing.T) {
	t.Parallel()
	o, p, lib := libraryRun(t)
	if _, err := pipeline.Run(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	if len(lib.asked) != 1 || !slices.Equal(lib.asked[0], []string{"halo-2-xbox", "okage-shadow-king-ps2"}) {
		t.Errorf("the library was asked about %v", lib.asked)
	}
	g, ok := p.asked("okage-shadow-king-ps2")
	if !ok {
		t.Fatal("the held library game was not priced")
	}
	if g.Ebay.Query != `Okage: Shadow King (ps2, "playstation 2")` || !g.ShelfOnly || g.Region != catalog.RegionNTSCU {
		t.Errorf("priced as %+v", g)
	}
	if _, ok := p.asked("halo-2-xbox"); ok {
		t.Error("a game of a platform the catalog lacks was priced")
	}
	e, ok := catalogEntry(t, o.DataDir, "okage-shadow-king-ps2")
	if !ok || !e.ShelfOnly || e.Info == nil || e.Info.Year != 2001 {
		t.Errorf("catalog.json entry = %+v", e)
	}
}

// Without a count or the library (a laptop, the catalog-only rewrite, a
// failed read), the shelved library games the last catalog.json carried
// stay: a run that cannot see the shelves neither adds nor drops one.
func TestTheShelvedLibraryGamesStayWhenTheShelvesCannotBeSeen(t *testing.T) {
	t.Parallel()
	o, _, _ := libraryRun(t)
	if _, err := pipeline.Run(context.Background(), o); err != nil {
		t.Fatal(err)
	}

	blind := o
	blind.Counter, blind.Library, blind.Now = nil, nil, runDay.Add(24*time.Hour)
	if _, err := pipeline.Run(context.Background(), blind); err != nil {
		t.Fatal(err)
	}
	if _, ok := catalogEntry(t, o.DataDir, "okage-shadow-king-ps2"); !ok {
		t.Error("a run without counts dropped the shelved library game")
	}

	failing := o
	failing.Library, failing.Now = &shelfLibrary{err: errors.New("supabase down")}, runDay.Add(48*time.Hour)
	if _, err := pipeline.Run(context.Background(), failing); err != nil {
		t.Fatalf("a failed library read failed the run: %v", err)
	}
	if _, ok := catalogEntry(t, o.DataDir, "okage-shadow-king-ps2"); !ok {
		t.Error("a failed library read dropped the shelved library game")
	}

	if err := pipeline.WriteCatalogOnly(o.DataDir, o.CatalogDir, runDay.Add(72*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if e, ok := catalogEntry(t, o.DataDir, "okage-shadow-king-ps2"); !ok || !e.ShelfOnly || e.Title != "Okage: Shadow King" {
		t.Errorf("the catalog-only rewrite lost the shelved library game: %+v", e)
	}

	// Once counted again and nobody keeps it, it leaves the catalog.
	o.Counter, o.Now = &countingShelf{}, runDay.Add(96*time.Hour)
	if _, err := pipeline.Run(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	if _, ok := catalogEntry(t, o.DataDir, "okage-shadow-king-ps2"); ok {
		t.Error("a game nobody keeps stayed in the catalog")
	}
}

// Nobody keeps a library game: the library is not asked at all.
func TestNoHeldLibraryGameAsksTheLibraryNothing(t *testing.T) {
	t.Parallel()
	o, _, lib := libraryRun(t)
	o.Counter = &countingShelf{rows: []mirror.ShelfCount{{GameID: "silent-hill-2-ps2", Owned: 3}}}
	if _, err := pipeline.Run(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	if len(lib.asked) != 0 {
		t.Errorf("the library was asked about %v", lib.asked)
	}
}

// aCode is any run of digits as long as a barcode.
var aCode = regexp.MustCompile(`\d{12,14}`)

// The guard: whatever a run with library games writes, under data/ or in the
// raw archive published beside it, names no barcode.
func TestNothingARunWritesNamesABarcode(t *testing.T) {
	t.Parallel()
	o, _, _ := libraryRun(t)
	o.RawDir = filepath.Join(o.DataDir, "raw")
	if _, err := pipeline.Run(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	if err := pipeline.WriteCatalogOnly(o.DataDir, o.CatalogDir, runDay.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	files := 0
	err := filepath.WalkDir(o.DataDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		files++
		var r io.Reader
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		r = f
		if strings.HasSuffix(path, ".gz") {
			if r, err = gzip.NewReader(f); err != nil {
				return err
			}
		}
		data, err := io.ReadAll(r)
		if err != nil {
			return err
		}
		if c := aCode.Find(data); c != nil {
			t.Errorf("%s names a code: %s", path, c)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files == 0 {
		t.Fatal("the run wrote nothing to check")
	}
}
