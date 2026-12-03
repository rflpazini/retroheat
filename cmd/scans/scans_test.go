package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/rflpazini/retroheat/internal/catalog"
	"github.com/rflpazini/retroheat/internal/library"
	"github.com/rflpazini/retroheat/internal/provider"
	"github.com/rflpazini/retroheat/internal/provider/ebay"
	"github.com/rflpazini/retroheat/internal/scanned"
)

var now = time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)

const month = 30 * 24 * time.Hour

var curated = []catalog.Game{
	{ID: "silent-hill-2-ps2", Title: "Silent Hill 2", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Variant: catalog.VariantNone,
		Ebay: catalog.EbayHints{Query: "Silent Hill 2 PS2", Negative: []string{"silent hill 3"}}},
	{ID: "silent-hill-3-ps2", Title: "Silent Hill 3", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Variant: catalog.VariantNone,
		Ebay: catalog.EbayHints{Query: "Silent Hill 3 PS2", Negative: []string{"silent hill 2"}}},
	{ID: "f-zero-gx-gamecube", Title: "F-Zero GX", Platform: catalog.GameCube, Region: catalog.RegionNTSCU, Variant: catalog.VariantNone,
		Ebay: catalog.EbayHints{Query: "F-Zero GX GameCube"}},
}

type answers map[string]struct {
	res ebay.Resolution
	err error
}

func (a answers) ResolveCode(_ context.Context, code string) (ebay.Resolution, error) {
	got, ok := a[code]
	if !ok {
		return ebay.Resolution{}, &ebay.Unresolved{Reason: "no eBay US listing carries this code"}
	}
	return got.res, got.err
}

func TestQueueTakesEachValidCodeOnceInOrder(t *testing.T) {
	t.Parallel()
	got := queue([]string{
		"2000000000015",   // first asked
		"2000000000022",   // second
		"2000000000015",   // asked twice
		"12345",           // not a barcode
		"2000000000010",   // a wrong check digit
		" 2000000000039 ", // with spaces
	})
	want := []string{"2000000000015", "2000000000022", "2000000000039"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("queue = %v, want %v", got, want)
	}
}

// A code eBay could not place waits retry before it is asked again; a miss
// with an unreadable day is asked again rather than forgotten.
func TestDueWaitsOutARecentMiss(t *testing.T) {
	t.Parallel()
	misses := []library.MissRow{
		{Code: "2000000000015", Checked: "2026-11-25"},
		{Code: "2000000000022", Checked: "2026-10-01"},
		{Code: "2000000000039", Checked: "yesterday"},
	}
	got := due([]string{"2000000000015", "2000000000022", "2000000000039", "2000000000046"}, misses, now, month)
	if want := "2000000000022,2000000000039,2000000000046"; strings.Join(got, ",") != want {
		t.Errorf("due = %v, want %s", got, want)
	}
}

// A code eBay did not answer for waits a day, not a month: long enough that
// a few bad codes cannot take the head of the queue every run and starve the
// rest, short enough that a passing outage costs a day. The day is the UTC
// day the miss was written.
func TestDueAsksACodeEBayDidNotAnswerForAgainTheNextDay(t *testing.T) {
	t.Parallel()
	noAnswer := noAnswerReason
	misses := []library.MissRow{
		{Code: "2000000000015", Checked: "2026-12-02", Reason: &noAnswer},
		{Code: "2000000000022", Checked: "2026-12-01", Reason: &noAnswer},
		{Code: "2000000000039", Checked: "2026-12-01", Reason: ptr("no product")},
	}
	codes := []string{"2000000000015", "2000000000022", "2000000000039"}
	if got := due(codes, misses, now, month); strings.Join(got, ",") != "2000000000022" {
		t.Errorf("due = %v, want only yesterday's unanswered code", got)
	}
	lastMinute := time.Date(2026, 12, 2, 23, 59, 0, 0, time.UTC)
	nextDay := time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	if got := due(codes[:1], misses, lastMinute, month); len(got) != 0 {
		t.Errorf("asked again the same day: %v", got)
	}
	if got := due(codes[:1], misses, nextDay, month); len(got) != 1 {
		t.Errorf("not asked again the next day: %v", got)
	}
}

func ptr[T any](v T) *T { return &v }

func TestApplyMatchesACuratedGameAndKeepsTheEdition(t *testing.T) {
	t.Parallel()
	store := scanned.Empty()
	o := apply(&store, curated, nil, ebay.Resolution{Code: "2000000000015", EPID: "9190", ProductTitle: "Silent Hill 2 [Greatest Hits] (PlayStation 2, 2002)",
		Name: "Silent Hill 2", Platform: catalog.PS2, Variant: catalog.VariantGreatestHits, Region: catalog.RegionNTSCU})
	if o.Status != matched || o.GameID != "silent-hill-2-ps2" || o.Variant != catalog.VariantGreatestHits {
		t.Fatalf("outcome = %+v, want a Greatest Hits match to Silent Hill 2", o)
	}
	if len(store.Games) != 0 {
		t.Error("a match must not add a game")
	}
	o = apply(&store, curated, nil, ebay.Resolution{Code: "2000000000022", ProductTitle: "Silent Hill 2 (PlayStation 2, 2001)",
		Name: "Silent Hill 2", Platform: catalog.PS2, Variant: catalog.VariantNone, Region: catalog.RegionNTSCU})
	if o.Status != matched || o.Variant != "" {
		t.Errorf("the game's own edition = %+v, want no variant", o)
	}
}

func TestApplyAddsAGameTheCatalogLacks(t *testing.T) {
	t.Parallel()
	store := scanned.Empty()
	o := apply(&store, curated, nil, ebay.Resolution{Code: "2000000000060", EPID: "42", ProductTitle: "Battle Stadium D.O.N (Nintendo GameCube, 2006)",
		Name: "Battle Stadium D.O.N", Platform: catalog.GameCube, Variant: catalog.VariantNone, Region: catalog.RegionNTSCJ, Year: 2006})
	if o.Status != added || o.GameID != "battle-stadium-d-o-n-gamecube" {
		t.Fatalf("outcome = %+v", o)
	}
	g := store.Games[0]
	if g.Region != catalog.RegionNTSCJ || g.Year != 2006 || !strings.Contains(g.Query, `(gamecube, "game cube")`) {
		t.Errorf("added %+v", g)
	}
	// The merged catalog must still be valid for the collector to run.
	if err := catalog.Validate(scanned.Merge(curated, store)); err != nil {
		t.Errorf("the added game makes the catalog invalid: %v", err)
	}
}

// A scanned Super Nintendo box joins the catalog with a query that names the
// console the way its sellers do (catalog.Platform.SearchWords, which has a
// group for every platform).
func TestAddedGamesSearchTheirConsoleByEveryName(t *testing.T) {
	t.Parallel()
	store := scanned.Empty()
	apply(&store, curated, nil, ebay.Resolution{Code: "0000000000017", EPID: "7", ProductTitle: "Super Metroid (Super Nintendo, 1994)",
		Name: "Super Metroid", Platform: catalog.SNES, Variant: catalog.VariantNone, Region: catalog.RegionNTSCU, Year: 1994})
	if len(store.Games) != 1 || store.Games[0].Query != `Super Metroid (snes, "super nintendo")` {
		t.Errorf("added %+v, want the query Super Metroid (snes, \"super nintendo\")", store.Games)
	}
}

func TestApplyNeverGuessesBetweenTwoGames(t *testing.T) {
	t.Parallel()
	loose := []catalog.Game{
		{ID: "silent-hill-ps2", Title: "Silent Hill", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Variant: catalog.VariantNone, Ebay: catalog.EbayHints{Query: "Silent Hill PS2"}},
		{ID: "silent-hill-origins-ps2", Title: "Silent Hill Origins", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Variant: catalog.VariantNone, Ebay: catalog.EbayHints{Query: "Silent Hill Origins PS2"}},
	}
	store := scanned.Empty()
	o := apply(&store, loose, nil, ebay.Resolution{Code: "2000000000077", ProductTitle: "Silent Hill Collection Origins (PlayStation 2, 2008)",
		Name: "Silent Hill Collection Origins", Platform: catalog.PS2, Region: catalog.RegionNTSCU})
	if o.Status != unresolved || !strings.Contains(o.Note, "silent-hill-ps2") || !strings.Contains(o.Note, "silent-hill-origins-ps2") {
		t.Errorf("outcome = %+v, want the candidates named and nothing matched", o)
	}
}

// okage is a box eBay names as a game the catalog lacks.
var okage = ebay.Resolution{Code: "2000000000060", EPID: "77", ProductTitle: "Okage: Shadow King (Sony PlayStation 2, 2001)",
	Name: "Okage - Shadow King", Platform: catalog.PS2, Variant: catalog.VariantNone, Region: catalog.RegionNTSCU, Year: 2001}

// A game only the library has is found, not added again: the box is that
// game, under the id the library gave it, and its row (title, region, year)
// stays the library's. The answer goes to the database alone; scanned.json,
// which the site publishes, does not get it.
func TestApplyFindsAGameOnlyTheLibraryHas(t *testing.T) {
	t.Parallel()
	store := scanned.Empty()
	held := []library.GameRow{{ID: "okage-shadow-king-ps2", Title: "Okage: Shadow King", Platform: catalog.PS2}}
	o := apply(&store, curated, held, okage)
	if o.Status != added || o.GameID != "okage-shadow-king-ps2" {
		t.Fatalf("outcome = %+v, want the library's game", o)
	}
	if len(store.Games) != 0 {
		t.Errorf("scanned.json got %+v", store.Games)
	}
}

// A library game of another name may hold the id eBay's name would get (a
// row keeps its id when a rebuild names its game otherwise): the box's game
// gets an id of its own, and the row is left alone.
func TestApplyMintsAroundALibraryGameOfAnotherName(t *testing.T) {
	t.Parallel()
	store := scanned.Empty()
	held := []library.GameRow{{ID: "okage-shadow-king-ps2", Title: "Shadow Hearts", Platform: catalog.PS2}}
	o := apply(&store, curated, held, okage)
	if o.Status != added || o.GameID != "okage-shadow-king-2-ps2" {
		t.Fatalf("outcome = %+v, want a new id", o)
	}
	if len(store.Games) != 1 || store.Games[0].ID != "okage-shadow-king-2-ps2" || store.Games[0].Title != "Okage - Shadow King" {
		t.Errorf("added %+v", store.Games)
	}
}

// Two library games of the box's title are not guessed between, as two
// catalog games are not.
func TestApplyNeverGuessesBetweenTwoLibraryGames(t *testing.T) {
	t.Parallel()
	store := scanned.Empty()
	held := []library.GameRow{
		{ID: "okage-shadow-king-ps2", Title: "Okage: Shadow King", Platform: catalog.PS2},
		{ID: "okage-shadow-king-ntsc-j-ps2", Title: "Okage: Shadow King", Platform: catalog.PS2},
	}
	o := apply(&store, curated, held, okage)
	if o.Status != unresolved || !strings.Contains(o.Note, "okage-shadow-king-ps2") || !strings.Contains(o.Note, "okage-shadow-king-ntsc-j-ps2") {
		t.Errorf("outcome = %+v, want both named and nothing found", o)
	}
	if len(store.Games) != 0 {
		t.Errorf("added %+v", store.Games)
	}
}

func TestNewIDStaysUniqueAndValid(t *testing.T) {
	t.Parallel()
	res := ebay.Resolution{Name: "Pokémon Colosseum & Friends", Platform: catalog.GameCube, Region: catalog.RegionNTSCJ}
	if got := newID(res, map[string]bool{}); got != "pokemon-colosseum-and-friends-gamecube" {
		t.Errorf("id = %q", got)
	}
	taken := map[string]bool{"pokemon-colosseum-and-friends-gamecube": true}
	if got := newID(res, taken); got != "pokemon-colosseum-and-friends-ntsc-j-gamecube" {
		t.Errorf("id with the plain one taken = %q", got)
	}
	taken["pokemon-colosseum-and-friends-ntsc-j-gamecube"] = true
	if got := newID(res, taken); got != "pokemon-colosseum-and-friends-2-gamecube" {
		t.Errorf("id with both taken = %q", got)
	}
}

func TestLookupSpendsTheBudgetAndStopsWhenRateLimited(t *testing.T) {
	t.Parallel()
	src := answers{
		"2000000000015": {res: ebay.Resolution{Code: "2000000000015", ProductTitle: "Silent Hill 2 [Greatest Hits] (PlayStation 2, 2002)", Name: "Silent Hill 2", Platform: catalog.PS2, Variant: catalog.VariantGreatestHits}},
		"2000000000039": {err: provider.ErrRateLimited},
	}
	store := scanned.Empty()
	done, waiting, err := lookup(context.Background(), src, nil, &store, curated, []string{"2000000000015", "2000000000022", "2000000000039", "2000000000046"}, 4)
	if err != nil || len(done) != 2 || waiting != 2 {
		t.Fatalf("budget 4: done %d, waiting %d, err %v; want 2 lookups, 2 left", len(done), waiting, err)
	}
	if done[1].Status != unresolved || done[1].Note == "" {
		t.Errorf("an unresolved answer is kept with its reason: %+v", done[1])
	}

	done, waiting, err = lookup(context.Background(), src, nil, &store, curated, []string{"2000000000039", "2000000000046"}, 100)
	if !errors.Is(err, provider.ErrRateLimited) || len(done) != 0 || waiting != 2 {
		t.Errorf("rate limited: done %d, waiting %d, err %v", len(done), waiting, err)
	}

	src["2000000000053"] = struct {
		res ebay.Resolution
		err error
	}{err: errors.New("ebay search by code 2000000000053: 500")}
	done, _, err = lookup(context.Background(), src, nil, &store, curated, []string{"2000000000053"}, 100)
	if err != nil || len(done) != 1 || done[0].Status != noAnswer || strings.Contains(done[0].Note, "2000000000053") {
		t.Errorf("a code eBay did not answer for is recorded as such, its note naming no code: %+v, %v", done, err)
	}
}

func TestParseCodesReadsPriceChecksListOrPlainLines(t *testing.T) {
	t.Parallel()
	csv := "barcode,game_id,title\n2000000000015,silent-hill-2-ps2,Silent Hill 2\n2000000000022,,\n"
	got, err := parseCodes(strings.NewReader(csv))
	if err != nil || strings.Join(got, ",") != "2000000000015,2000000000022" {
		t.Errorf("csv: %v, %v", got, err)
	}
	got, err = parseCodes(strings.NewReader("2000000000015\n\n2000000000022\n"))
	if err != nil || strings.Join(got, ",") != "2000000000015,2000000000022" {
		t.Errorf("lines: %v, %v", got, err)
	}
}

// A placed box keeps the edition eBay printed on it, with its game; a code
// eBay could not place is a miss of the day, with why; so is a code eBay did
// not answer for, which due asks about again the next day.
func TestToDatabaseWritesEachAnswer(t *testing.T) {
	t.Parallel()
	games := []catalog.Game{{ID: "silent-hill-2-ps2", Title: "Silent Hill 2", Platform: catalog.PS2, Region: catalog.RegionNTSCU, Variant: catalog.VariantNone}}
	looked := []outcome{
		{Code: "2000000000015", Status: matched, GameID: "silent-hill-2-ps2", Variant: catalog.VariantGreatestHits},
		{Code: "2000000000022", Status: matched, GameID: "silent-hill-2-ps2"},
		{Code: "2000000000039", Status: unresolved, Note: "no product"},
		{Code: "2000000000046", Status: noAnswer, Note: noAnswerReason},
		{Code: "2000000000053", Status: matched, GameID: "a-game-nobody-has-ps2"},
	}
	gameRows, codeRows, missRows := toDatabase(looked, games, "2026-12-03T12:00:00Z", "2026-12-03")
	if len(gameRows) != 1 || gameRows[0].ID != "silent-hill-2-ps2" || !gameRows[0].InCatalog {
		t.Errorf("games = %+v", gameRows)
	}
	if len(codeRows) != 2 || codeRows[0].Variant == nil || *codeRows[0].Variant != catalog.VariantGreatestHits || codeRows[1].Variant != nil || codeRows[1].Source != "scan" {
		t.Errorf("codes = %+v", codeRows)
	}
	if len(missRows) != 2 || missRows[0].Code != "2000000000039" || missRows[0].Checked != "2026-12-03" || *missRows[0].Reason != "no product" ||
		missRows[1].Code != "2000000000046" || *missRows[1].Reason != noAnswerReason {
		t.Errorf("misses = %+v", missRows)
	}
}

// A box found as a game only the library has writes its code alone: the
// game's row is the library's, title, region and year.
func TestToDatabaseLeavesALibraryGamesRowAlone(t *testing.T) {
	t.Parallel()
	looked := []outcome{{Code: "2000000000060", Status: added, GameID: "okage-shadow-king-ps2"}}
	gameRows, codeRows, _ := toDatabase(looked, curated, "2026-12-03T12:00:00Z", "2026-12-03")
	if len(gameRows) != 0 {
		t.Errorf("games = %+v, want none", gameRows)
	}
	if len(codeRows) != 1 || codeRows[0].GameID != "okage-shadow-king-ps2" || codeRows[0].Source != library.SourceScan || codeRows[0].Variant != nil {
		t.Errorf("codes = %+v", codeRows)
	}
}

// The library's games are read once a platform, however many boxes eBay
// names there, and only for platforms eBay names a product on.
func TestLookupReadsTheLibrarysGamesOnceAPlatform(t *testing.T) {
	t.Parallel()
	src := answers{
		"2000000000060": {res: okage},
		"2000000000084": {res: ebay.Resolution{Code: "2000000000084", Name: "Shadow Hearts", Platform: catalog.PS2, Region: catalog.RegionNTSCU}},
		"2000000000091": {res: ebay.Resolution{Code: "2000000000091", Name: "Battle Stadium D.O.N", Platform: catalog.GameCube, Region: catalog.RegionNTSCJ}},
	}
	reads := map[catalog.Platform]int{}
	read := func(_ context.Context, p catalog.Platform) ([]library.GameRow, error) {
		reads[p]++
		return []library.GameRow{{ID: "okage-shadow-king-ps2", Title: "Okage: Shadow King", Platform: catalog.PS2}}, nil
	}
	store := scanned.Empty()
	done, _, err := lookup(context.Background(), src, read, &store, curated, []string{"2000000000060", "2000000000084", "2000000000077", "2000000000091"}, 100)
	if err != nil {
		t.Fatal(err)
	}
	if reads[catalog.PS2] != 1 || reads[catalog.GameCube] != 1 || len(reads) != 2 {
		t.Errorf("reads = %v, want one for each platform eBay named a product on", reads)
	}
	if done[0].GameID != "okage-shadow-king-ps2" || done[1].GameID != "shadow-hearts-ps2" {
		t.Errorf("done = %+v", done)
	}
}

// The summary counts what the run did, the codes eBay did not answer for
// apart, and names no code.
func TestSummaryCountsEachOutcome(t *testing.T) {
	t.Parallel()
	done := []outcome{
		{Code: "2000000000015", Status: matched, Note: fromTheLibrary},
		{Code: "2000000000022", Status: added},
		{Code: "2000000000039", Status: unresolved},
		{Code: "2000000000046", Status: noAnswer, Note: noAnswerReason},
	}
	got := strings.Join(summary(done, 3), "\n")
	want := "looked up 4 (1 in the library, no call): 1 matched, 1 added, 1 unresolved; 3 still queued\n1 codes eBay did not answer; asked again tomorrow"
	if got != want {
		t.Errorf("summary =\n%s\nwant\n%s", got, want)
	}
}
