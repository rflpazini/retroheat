package mirror_test

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/rflpazini/retroheat/internal/catalog"
	"github.com/rflpazini/retroheat/internal/library"
	"github.com/rflpazini/retroheat/internal/mirror"
)

// fakeLibrary is enough of PostgREST for the library's tables: rows by
// primary key, merge-duplicates upserts, in.() filters, limit and offset,
// and a log of every request.
type fakeLibrary struct {
	mu       sync.Mutex
	tables   map[string]map[string]map[string]any // table -> pk -> row
	requests []string
	posts    map[string][]int // table -> rows per upsert
	fail     map[string]int   // table -> status every request answers
	// failDelete makes the nth delete (from 1) answer a conflict.
	failDelete, deletes int
}

// The tables that name a game a person holds have composite keys; the fake
// files their rows under a made-up key and sorts them by game.
var primaryKey = map[string]string{
	"library_games": "id", "library_codes": "code", "barcode_misses": "code",
	"collection_items": "game_id", "saved_games": "game_id", "barcode_reports": "game_id", "price_points": "game_id",
}

func newFakeLibrary(t *testing.T) (*fakeLibrary, *mirror.Supabase) {
	t.Helper()
	f := &fakeLibrary{tables: map[string]map[string]map[string]any{}, posts: map[string][]int{}, fail: map[string]int{}}
	srv := httptest.NewServer(f.handler(t))
	t.Cleanup(srv.Close)
	return f, mirror.NewSupabase(srv.URL, "service-key", mirror.WithBatchSize(2), mirror.WithPageSize(2))
}

func (f *fakeLibrary) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.requests = append(f.requests, r.Method+" "+r.URL.RequestURI())
		if r.Header.Get("apikey") != "service-key" || r.Header.Get("Authorization") != "Bearer service-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		table := strings.TrimPrefix(r.URL.Path, "/rest/v1/")
		pk, ok := primaryKey[table]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if status := f.fail[table]; status != 0 {
			w.WriteHeader(status)
			fmt.Fprint(w, `{"message":"duplicate key value violates unique constraint","details":"Key (code)=(2000000000002) already exists."}`)
			return
		}
		if f.tables[table] == nil {
			f.tables[table] = map[string]map[string]any{}
		}
		switch r.Method {
		case http.MethodPost:
			if r.URL.Query().Get("on_conflict") != pk || !strings.Contains(r.Header.Get("Prefer"), "resolution=merge-duplicates") {
				t.Errorf("%s: upsert without merge on %s: %s %v", table, pk, r.URL.RawQuery, r.Header.Get("Prefer"))
			}
			var rows []map[string]any
			if err := json.NewDecoder(r.Body).Decode(&rows); err != nil {
				t.Errorf("%s: body is not a list of rows: %v", table, err)
			}
			for _, row := range rows {
				// PostgREST takes a batch's columns from its rows, which must
				// all name the same ones.
				if !slices.Equal(slices.Sorted(maps.Keys(row)), slices.Sorted(maps.Keys(rows[0]))) {
					t.Errorf("%s: rows of one batch name different columns: %v and %v", table, rows[0], row)
				}
				// merge-duplicates updates the columns the batch names and
				// leaves the others as they were.
				had := f.tables[table][row[pk].(string)]
				if had == nil {
					had = map[string]any{}
				}
				maps.Copy(had, row)
				f.tables[table][row[pk].(string)] = had
			}
			f.posts[table] = append(f.posts[table], len(rows))
			w.WriteHeader(http.StatusCreated)
		case http.MethodGet:
			var out []map[string]any
			for _, row := range f.tables[table] {
				if matches(r.URL.Query(), row) {
					out = append(out, row)
				}
			}
			slices.SortFunc(out, func(a, b map[string]any) int { return strings.Compare(a[pk].(string), b[pk].(string)) })
			offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
			limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
			if offset > len(out) {
				offset = len(out)
			}
			out = out[offset:]
			if limit > 0 && limit < len(out) {
				out = out[:limit]
			}
			if out == nil {
				out = []map[string]any{}
			}
			_ = json.NewEncoder(w).Encode(out)
		case http.MethodDelete:
			if f.deletes++; f.deletes == f.failDelete {
				w.WriteHeader(http.StatusConflict)
				fmt.Fprint(w, `{"message":"update or delete on table \"library_games\" violates foreign key constraint"}`)
				return
			}
			gone := []map[string]any{}
			for key, row := range f.tables[table] {
				if matches(r.URL.Query(), row) {
					gone = append(gone, row)
					delete(f.tables[table], key)
				}
			}
			if strings.Contains(r.Header.Get("Prefer"), "return=representation") {
				_ = json.NewEncoder(w).Encode(gone)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})
}

// matches applies the in.() and eq. filters the mirror sends.
func matches(q map[string][]string, row map[string]any) bool {
	for col, vals := range q {
		switch col {
		case "select", "order", "limit", "offset":
			continue
		}
		v := vals[0]
		got := fmt.Sprint(row[col])
		if b, ok := row[col].(bool); ok {
			got = strconv.FormatBool(b)
		}
		switch {
		case strings.HasPrefix(v, "in.(") && strings.HasSuffix(v, ")"):
			if !slices.Contains(strings.Split(v[4:len(v)-1], ","), got) {
				return false
			}
		case strings.HasPrefix(v, "eq."):
			if got != v[3:] {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func ptr[T any](v T) *T { return &v }

func someGames() []library.GameRow {
	return []library.GameRow{
		{ID: "spider-man-web-of-shadows-ps2", Title: "Spider-Man: Web of Shadows", Platform: catalog.PS2, Region: ptr(catalog.RegionNTSCU), Year: ptr(2008), InCatalog: true, UpdatedAt: "2026-12-03T12:00:00Z"},
		{ID: "okage-shadow-king-ps2", Title: "Okage: Shadow King", Platform: catalog.PS2, Region: ptr(catalog.RegionNTSCU), UpdatedAt: "2026-12-03T12:00:00Z"},
		{ID: "a-korean-game-ps2", Title: "A Korean Game", Platform: catalog.PS2, UpdatedAt: "2026-12-03T12:00:00Z"},
	}
}

func someCodes() []library.CodeRow {
	return []library.CodeRow{
		{Code: "2000000000001", GameID: "spider-man-web-of-shadows-ps2", Region: ptr(catalog.RegionNTSCU), Serial: ptr("SLUS-21822"), Source: library.SourceRedump, UpdatedAt: "2026-12-03T12:00:00Z"},
		{Code: "2000000000002", GameID: "spider-man-web-of-shadows-ps2", Source: library.SourceCatalog, UpdatedAt: "2026-12-03T12:00:00Z"},
		{Code: "2000000000003", GameID: "okage-shadow-king-ps2", Variant: ptr(catalog.VariantGreatestHits), Source: library.SourceScan, UpdatedAt: "2026-12-03T12:00:00Z"},
	}
}

// Rows go up in batches, each one merging on the table's key, and every row
// carries every column, null included, but a game's unknown year: PostgREST
// takes a batch's columns from its rows, so the games without one go in
// batches of their own that leave the year out.
func TestLibraryUpsertsBatchEveryColumn(t *testing.T) {
	t.Parallel()
	f, s := newFakeLibrary(t)
	ctx := context.Background()
	if err := s.UpsertLibraryGames(ctx, someGames()); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertLibraryCodes(ctx, someCodes()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.posts["library_games"], []int{1, 2}) || !slices.Equal(f.posts["library_codes"], []int{2, 1}) {
		t.Errorf("batches = %v", f.posts)
	}
	korean := f.tables["library_games"]["a-korean-game-ps2"]
	for _, col := range []string{"id", "title", "platform", "region", "in_catalog", "updated_at"} {
		if _, ok := korean[col]; !ok {
			t.Errorf("library_games row lacks %s: %v", col, korean)
		}
	}
	if _, sent := korean["year"]; korean["region"] != nil || sent {
		t.Errorf("an unknown region must be null, and an unknown year not sent: %v", korean)
	}
	code := f.tables["library_codes"]["2000000000002"]
	for _, col := range []string{"code", "game_id", "region", "serial", "variant", "source", "updated_at"} {
		if _, ok := code[col]; !ok {
			t.Errorf("library_codes row lacks %s: %v", col, code)
		}
	}
	if err := s.UpsertLibraryGames(ctx, nil); err != nil || len(f.posts["library_games"]) != 2 {
		t.Errorf("nothing to send made a request: %v", err)
	}
}

// A writer that does not know a game's year (a catalog entry with no info,
// the scan job) must not blank the year the library already gave it.
func TestLibraryUpsertNeverBlanksAKnownYear(t *testing.T) {
	t.Parallel()
	f, s := newFakeLibrary(t)
	ctx := context.Background()
	known := library.GameRow{ID: "okage-shadow-king-ps2", Title: "Okage: Shadow King", Platform: catalog.PS2, Year: ptr(2001), UpdatedAt: "2026-12-01T00:00:00Z"}
	if err := s.UpsertLibraryGames(ctx, []library.GameRow{known}); err != nil {
		t.Fatal(err)
	}
	again := known
	again.Year, again.UpdatedAt = nil, "2026-12-03T00:00:00Z"
	rows := []library.GameRow{
		again,
		{ID: "a-ps2", Title: "A", Platform: catalog.PS2, Year: ptr(2002), UpdatedAt: "2026-12-03T00:00:00Z"},
		{ID: "b-ps2", Title: "B", Platform: catalog.PS2, UpdatedAt: "2026-12-03T00:00:00Z"},
		{ID: "c-ps2", Title: "C", Platform: catalog.PS2, Year: ptr(2003), UpdatedAt: "2026-12-03T00:00:00Z"},
		{ID: "d-ps2", Title: "D", Platform: catalog.PS2, UpdatedAt: "2026-12-03T00:00:00Z"},
	}
	if err := s.UpsertLibraryGames(ctx, rows); err != nil {
		t.Fatal(err)
	}
	okage := f.tables["library_games"]["okage-shadow-king-ps2"]
	if okage["year"] != float64(2001) || okage["updated_at"] != "2026-12-03T00:00:00Z" {
		t.Errorf("okage = %v, want its year kept and the rest written", okage)
	}
	if f.tables["library_games"]["c-ps2"]["year"] != float64(2003) {
		t.Errorf("c = %v", f.tables["library_games"]["c-ps2"])
	}
	games, err := s.LibraryGames(ctx, []string{"b-ps2"})
	if err != nil || len(games) != 1 || games[0].Year != nil {
		t.Errorf("b = %+v, %v; want no year", games, err)
	}
}

// A rebuild keeps the ids the database gave, so it reads every game there,
// a page at a time.
func TestLibraryReadsEveryGame(t *testing.T) {
	t.Parallel()
	f, s := newFakeLibrary(t)
	ctx := context.Background()
	if err := s.UpsertLibraryGames(ctx, someGames()); err != nil {
		t.Fatal(err)
	}
	games, err := s.AllLibraryGames(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, g := range games {
		ids = append(ids, g.ID)
	}
	if strings.Join(ids, ",") != "a-korean-game-ps2,okage-shadow-king-ps2,spider-man-web-of-shadows-ps2" || games[2].Title != "Spider-Man: Web of Shadows" {
		t.Errorf("AllLibraryGames = %+v", games)
	}
	f.fail["library_games"] = http.StatusInternalServerError
	if _, err := s.AllLibraryGames(ctx); err == nil {
		t.Error("a failed read returned no error")
	}
}

// The scan job reads one platform's games, to find a game eBay names and
// to keep clear of the ids they hold.
func TestLibraryReadsTheGamesOfAPlatform(t *testing.T) {
	t.Parallel()
	f, s := newFakeLibrary(t)
	ctx := context.Background()
	games := append(someGames(), library.GameRow{ID: "okage-shadow-king-ps3", Title: "Okage: Shadow King", Platform: catalog.PS3, UpdatedAt: "2026-12-03T12:00:00Z"})
	if err := s.UpsertLibraryGames(ctx, games); err != nil {
		t.Fatal(err)
	}
	got, err := s.LibraryGamesOn(ctx, catalog.PS3)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "okage-shadow-king-ps3" || got[0].Title != "Okage: Shadow King" {
		t.Errorf("LibraryGamesOn(ps3) = %+v", got)
	}
	if got, _ := s.LibraryGamesOn(ctx, catalog.PS2); len(got) != 3 {
		t.Errorf("LibraryGamesOn(ps2) = %d games, want 3", len(got))
	}
	f.fail["library_games"] = http.StatusInternalServerError
	if _, err := s.LibraryGamesOn(ctx, catalog.PS2); err == nil {
		t.Error("a failed read returned no error")
	}
}

// seed puts rows straight into the fake's table, under made-up keys.
func (f *fakeLibrary) seed(table string, rows ...map[string]any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.tables[table] == nil {
		f.tables[table] = map[string]map[string]any{}
	}
	for i, row := range rows {
		f.tables[table][fmt.Sprint(len(f.tables[table]), "-", i)] = row
	}
}

// A prune reads the codes that still name the games it may delete, and
// whether anything holds them: a shelf (sold or not), a saved list, a
// barcode report, or price history. Ids nothing names are simply absent.
func TestLibraryReadsWhatNamesAGame(t *testing.T) {
	t.Parallel()
	f, s := newFakeLibrary(t)
	ctx := context.Background()
	if err := s.UpsertLibraryGames(ctx, someGames()); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertLibraryCodes(ctx, someCodes()); err != nil {
		t.Fatal(err)
	}
	codes, err := s.LibraryCodesOf(ctx, []string{"spider-man-web-of-shadows-ps2", "a-korean-game-ps2"})
	if err != nil {
		t.Fatal(err)
	}
	if len(codes) != 2 || codes[0].GameID != "spider-man-web-of-shadows-ps2" || codes[1].GameID != "spider-man-web-of-shadows-ps2" {
		t.Errorf("LibraryCodesOf = %+v", codes)
	}

	f.seed("collection_items", map[string]any{"user_id": "u1", "game_id": "okage-shadow-king-ps2", "sold_on": "2026-11-01"})
	f.seed("saved_games", map[string]any{"user_id": "u2", "game_id": "a-korean-game-ps2"}, map[string]any{"user_id": "u3", "game_id": "a-korean-game-ps2"})
	f.seed("barcode_reports", map[string]any{"user_id": "u4", "game_id": "spider-man-web-of-shadows-ps2"}, map[string]any{"user_id": "u4", "game_id": "not-asked-ps2"})
	f.seed("price_points", map[string]any{"game_id": "priced-once-ps2", "d": "2026-11-01"}, map[string]any{"game_id": "priced-once-ps2", "d": "2026-11-02"})
	held, err := s.HeldGames(ctx, []string{"okage-shadow-king-ps2", "a-korean-game-ps2", "spider-man-web-of-shadows-ps2", "priced-once-ps2", "nobodys-ps2"})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]bool{"okage-shadow-king-ps2": true, "a-korean-game-ps2": true, "spider-man-web-of-shadows-ps2": true, "priced-once-ps2": true}; !maps.Equal(held, want) {
		t.Errorf("HeldGames = %v, want %v", held, want)
	}

	for _, table := range []string{"library_codes", "collection_items", "saved_games", "barcode_reports", "price_points"} {
		f.fail[table] = http.StatusInternalServerError
		_, errCodes := s.LibraryCodesOf(ctx, []string{"okage-shadow-king-ps2"})
		_, errHeld := s.HeldGames(ctx, []string{"okage-shadow-king-ps2"})
		if (table == "library_codes" && errCodes == nil) || (table != "library_codes" && errHeld == nil) {
			t.Errorf("a failed read of %s returned no error", table)
		}
		delete(f.fail, table)
	}
}

// A prune deletes the games it names that are not the catalog's, a chunk
// per request, and says how many went; an empty list sends nothing.
func TestLibraryDeletesGamesNotInTheCatalog(t *testing.T) {
	t.Parallel()
	f, s := newFakeLibrary(t)
	ctx := context.Background()
	if err := s.UpsertLibraryGames(ctx, someGames()); err != nil {
		t.Fatal(err)
	}
	f.requests = nil
	if n, err := s.DeleteLibraryGames(ctx, nil); err != nil || n != 0 || len(f.requests) != 0 {
		t.Fatalf("deleting nothing: %d, %v, sent %v", n, err, f.requests)
	}
	n, err := s.DeleteLibraryGames(ctx, []string{"okage-shadow-king-ps2", "spider-man-web-of-shadows-ps2", "a-korean-game-ps2"})
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("deleted %d, want 2: the catalog's game stays", n)
	}
	games, _ := s.AllLibraryGames(ctx)
	if len(games) != 1 || games[0].ID != "spider-man-web-of-shadows-ps2" {
		t.Errorf("left = %+v", games)
	}
	for _, req := range f.requests {
		if strings.HasPrefix(req, "DELETE") && !strings.Contains(req, "in_catalog=eq.false") {
			t.Errorf("a delete without the catalog filter: %s", req)
		}
	}
	f.fail["library_games"] = http.StatusConflict
	if n, err := s.DeleteLibraryGames(ctx, []string{"spider-man-web-of-shadows-ps2"}); err == nil || n != 0 {
		t.Errorf("a refused delete = %d, %v", n, err)
	}
}

// A delete refused part way says how many went before it: a code may come
// to name a game between the reads and the delete.
func TestLibraryDeleteCountsWhatWentBeforeARefusal(t *testing.T) {
	t.Parallel()
	f, s := newFakeLibrary(t)
	ctx := context.Background()
	var rows []library.GameRow
	var ids []string
	for i := range 150 {
		id := fmt.Sprintf("left-behind-%03d-ps2", i)
		rows = append(rows, library.GameRow{ID: id, Title: id, Platform: catalog.PS2, UpdatedAt: "2026-12-03T12:00:00Z"})
		ids = append(ids, id)
	}
	if err := s.UpsertLibraryGames(ctx, rows); err != nil {
		t.Fatal(err)
	}
	f.failDelete = 2
	n, err := s.DeleteLibraryGames(ctx, ids)
	if err == nil || n != 100 {
		t.Errorf("DeleteLibraryGames = %d, %v; want the first chunk's 100 and the refusal", n, err)
	}
}

func TestLibraryReadsByCodeByGameAndBySource(t *testing.T) {
	t.Parallel()
	_, s := newFakeLibrary(t)
	ctx := context.Background()
	if err := s.UpsertLibraryGames(ctx, someGames()); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertLibraryCodes(ctx, someCodes()); err != nil {
		t.Fatal(err)
	}

	hits, err := s.LookupCodes(ctx, []string{"2000000000003", "2999999999999", "2000000000001"})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 2 || hits[0].Code != "2000000000001" || *hits[0].Serial != "SLUS-21822" || hits[1].GameID != "okage-shadow-king-ps2" || *hits[1].Variant != catalog.VariantGreatestHits {
		t.Errorf("LookupCodes = %+v", hits)
	}

	games, err := s.LibraryGames(ctx, []string{"okage-shadow-king-ps2", "a-korean-game-ps2", "not-a-game-ps2"})
	if err != nil {
		t.Fatal(err)
	}
	if len(games) != 2 || games[0].ID != "a-korean-game-ps2" || games[0].Region != nil || games[1].Title != "Okage: Shadow King" {
		t.Errorf("LibraryGames = %+v", games)
	}

	owned, err := s.LibraryCodesFrom(ctx, library.SourceCatalog, library.SourceScan, library.SourceReport)
	if err != nil {
		t.Fatal(err)
	}
	if len(owned) != 2 || owned[0].Source != library.SourceCatalog || owned[1].Source != library.SourceScan {
		t.Errorf("LibraryCodesFrom = %+v", owned)
	}

	none, err := s.LookupCodes(ctx, nil)
	if err != nil || len(none) != 0 {
		t.Errorf("looking up nothing = %v, %v", none, err)
	}
}

// A code eBay could not place is kept with the day it was asked, so the
// scan job waits before asking again; codes never asked are simply absent.
func TestBarcodeMissesAreKeptByCode(t *testing.T) {
	t.Parallel()
	f, s := newFakeLibrary(t)
	ctx := context.Background()
	misses := []library.MissRow{
		{Code: "2000000000015", Checked: "2026-12-01", Reason: ptr("no product")},
		{Code: "2000000000022", Checked: "2026-12-02"},
		{Code: "2000000000039", Checked: "2026-12-03", Reason: ptr("platform not tracked: snes")},
	}
	if err := s.UpsertBarcodeMisses(ctx, misses); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.posts["barcode_misses"], []int{2, 1}) {
		t.Errorf("batches = %v", f.posts["barcode_misses"])
	}
	if row := f.tables["barcode_misses"]["2000000000022"]; row["reason"] != nil || row["checked"] != "2026-12-02" {
		t.Errorf("a miss without a reason = %v", row)
	}
	got, err := s.BarcodeMisses(ctx, []string{"2000000000039", "2000000000046", "2000000000015"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Code != "2000000000015" || *got[0].Reason != "no product" || got[1].Checked != "2026-12-03" {
		t.Errorf("BarcodeMisses = %+v", got)
	}
	f.fail["barcode_misses"] = http.StatusBadRequest
	if err := s.UpsertBarcodeMisses(ctx, misses); err == nil {
		t.Error("UpsertBarcodeMisses hid a failure")
	}
	if _, err := s.BarcodeMisses(ctx, []string{"2000000000015"}); err == nil {
		t.Error("BarcodeMisses hid a failure")
	}
}

// A delete takes only the named codes the given sources gave: a code the
// database has from elsewhere stays. Nothing to delete sends nothing, so a
// filter can never be left empty.
func TestLibraryDeletesOnlyTheNamedCodesOfTheGivenSources(t *testing.T) {
	t.Parallel()
	f, s := newFakeLibrary(t)
	ctx := context.Background()
	if err := s.UpsertLibraryCodes(ctx, someCodes()); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteLibraryCodes(ctx, []string{"2000000000001", "2000000000002"}, library.SourceCatalog, library.SourceReport); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.tables["library_codes"]["2000000000002"]; ok {
		t.Error("the catalog's code was not deleted")
	}
	if _, ok := f.tables["library_codes"]["2000000000001"]; !ok {
		t.Error("Redump's code was deleted")
	}
	before := len(f.requests)
	if err := s.DeleteLibraryCodes(ctx, nil, library.SourceCatalog); err != nil || len(f.requests) != before {
		t.Errorf("deleting nothing sent %d requests: %v", len(f.requests)-before, err)
	}
	codes := make([]string, 150)
	for i := range codes {
		codes[i] = fmt.Sprintf("2%012d", i)
	}
	if err := s.DeleteLibraryCodes(ctx, codes, library.SourceCatalog); err != nil || len(f.requests) != before+2 {
		t.Errorf("150 codes took %d requests, want 2: %v", len(f.requests)-before, err)
	}
	f.fail["library_codes"] = http.StatusBadRequest
	if err := s.DeleteLibraryCodes(ctx, codes, library.SourceCatalog); err == nil || !strings.Contains(err.Error(), "400") {
		t.Errorf("a refused delete = %v", err)
	}
}

// Long lists are asked for in pieces, so no request outgrows a URL.
func TestLibraryReadsALongListInPieces(t *testing.T) {
	t.Parallel()
	f, s := newFakeLibrary(t)
	codes := make([]string, 250)
	for i := range codes {
		codes[i] = fmt.Sprintf("2%012d", i)
	}
	if _, err := s.LookupCodes(context.Background(), codes); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, r := range f.requests {
		if strings.HasPrefix(r, "GET /rest/v1/library_codes") {
			n++
			if len(r) > 4096 {
				t.Errorf("a request of %d bytes", len(r))
			}
		}
	}
	if n != 3 {
		t.Errorf("%d requests for 250 codes, want 3", n)
	}
}

func TestLibraryReportsTheServersAnswer(t *testing.T) {
	t.Parallel()
	f, s := newFakeLibrary(t)
	ctx := context.Background()
	f.fail["library_games"] = http.StatusBadRequest
	f.fail["library_codes"] = http.StatusConflict
	if err := s.UpsertLibraryGames(ctx, someGames()); err == nil || !strings.Contains(err.Error(), "400") {
		t.Errorf("UpsertLibraryGames err = %v", err)
	}
	if err := s.UpsertLibraryCodes(ctx, someCodes()); err == nil || !strings.Contains(err.Error(), "409") {
		t.Errorf("UpsertLibraryCodes err = %v", err)
	}
	if _, err := s.LookupCodes(ctx, []string{"2000000000001"}); err == nil {
		t.Error("LookupCodes hid a failure")
	}
	if _, err := s.LibraryCodesFrom(ctx, library.SourceCatalog); err == nil {
		t.Error("LibraryCodesFrom hid a failure")
	}
	if _, err := s.LibraryGames(ctx, []string{"okage-shadow-king-ps2"}); err == nil {
		t.Error("LibraryGames hid a failure")
	}
}
