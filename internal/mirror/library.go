package mirror

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/rflpazini/retroheat/internal/catalog"
	"github.com/rflpazini/retroheat/internal/library"
)

// The game library's tables (supabase/migrations/0009_library.sql) are the
// only place barcodes live. They are closed to the site's keys; these
// methods, with the service role, are how cmd/library, cmd/scans and the
// collector reach them.

// inChunk caps the values one in.() filter carries, so a request never
// outgrows a URL.
const inChunk = 100

const (
	gameColumns = "id,title,platform,region,year,in_catalog,updated_at"
	codeColumns = "code,game_id,region,serial,variant,source,updated_at"
	missColumns = "code,checked,reason"
)

// UpsertLibraryGames writes games in batches, each merging on the id. The
// games with a year go first; those without one follow in batches of their
// own, whose rows leave the year out, so the merge keeps the year a game
// already has (PostgREST takes a batch's columns from its rows).
func (s *Supabase) UpsertLibraryGames(ctx context.Context, rows []library.GameRow) error {
	var dated, undated []library.GameRow
	for _, r := range rows {
		if r.Year != nil {
			dated = append(dated, r)
		} else {
			undated = append(undated, r)
		}
	}
	if err := upsertAll(ctx, s, "library_games", "id", dated); err != nil {
		return err
	}
	return upsertAll(ctx, s, "library_games", "id", undated)
}

// UpsertLibraryCodes writes codes in batches, each merging on the code.
// Every game a code names must already be there.
func (s *Supabase) UpsertLibraryCodes(ctx context.Context, rows []library.CodeRow) error {
	return upsertAll(ctx, s, "library_codes", "code", rows)
}

// UpsertBarcodeMisses keeps the codes eBay could not place, merging on the
// code, so a later miss moves the day it was asked.
func (s *Supabase) UpsertBarcodeMisses(ctx context.Context, rows []library.MissRow) error {
	return upsertAll(ctx, s, "barcode_misses", "code", rows)
}

func upsertAll[T any](ctx context.Context, s *Supabase, table, key string, rows []T) error {
	for start := 0; start < len(rows); start += s.batchSize {
		end := min(start+s.batchSize, len(rows))
		if err := s.write(ctx, table, key, rows[start:end]); err != nil {
			return fmt.Errorf("upsert %s %d-%d of %d: %w", table, start, end, len(rows), err)
		}
	}
	return nil
}

// DeleteLibraryCodes removes the codes among codes that one of sources gave,
// a chunk per request; a code the database has from another source stays.
// An empty list sends nothing, so the filter is never left open.
func (s *Supabase) DeleteLibraryCodes(ctx context.Context, codes []string, sources ...string) error {
	for start := 0; start < len(codes); start += inChunk {
		chunk := codes[start:min(start+inChunk, len(codes))]
		q := url.Values{
			"code":   {"in.(" + strings.Join(chunk, ",") + ")"},
			"source": {"in.(" + strings.Join(sources, ",") + ")"},
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodDelete, s.baseURL+"/rest/v1/library_codes?"+q.Encode(), nil)
		if err != nil {
			return err
		}
		s.authorize(req)
		req.Header.Set("Prefer", "return=minimal")
		if err := s.do(req, nil); err != nil {
			return fmt.Errorf("delete library_codes %d-%d of %d: %w", start, start+len(chunk), len(codes), err)
		}
	}
	return nil
}

// LookupCodes returns the rows of the codes the library knows among codes,
// in code order. A code it does not know is simply absent.
func (s *Supabase) LookupCodes(ctx context.Context, codes []string) ([]library.CodeRow, error) {
	return readIn[library.CodeRow](ctx, s, "library_codes", codeColumns, "code", codes)
}

// BarcodeMisses returns the misses among codes, in code order.
func (s *Supabase) BarcodeMisses(ctx context.Context, codes []string) ([]library.MissRow, error) {
	return readIn[library.MissRow](ctx, s, "barcode_misses", missColumns, "code", codes)
}

// LibraryGames returns the games among ids, in id order.
func (s *Supabase) LibraryGames(ctx context.Context, ids []string) ([]library.GameRow, error) {
	return readIn[library.GameRow](ctx, s, "library_games", gameColumns, "id", ids)
}

// AllLibraryGames returns every game the library holds, in id order, a page
// at a time: the ids people's shelves hold, which a rebuild keeps.
func (s *Supabase) AllLibraryGames(ctx context.Context) ([]library.GameRow, error) {
	return readPages[library.GameRow](ctx, s, "library_games", gameColumns, "id", nil)
}

// LibraryGamesOn returns every game the library holds on platform p, in id
// order, a page at a time: the games the scan job finds eBay's products
// among, and the ids it must not mint again.
func (s *Supabase) LibraryGamesOn(ctx context.Context, p catalog.Platform) ([]library.GameRow, error) {
	return readPages[library.GameRow](ctx, s, "library_games", gameColumns, "id", url.Values{"platform": {"eq." + string(p)}})
}

// LibraryCodesOf returns the code rows naming any of the games ids, in code
// order, a chunk of ids per request.
func (s *Supabase) LibraryCodesOf(ctx context.Context, ids []string) ([]library.CodeRow, error) {
	var all []library.CodeRow
	for start := 0; start < len(ids); start += inChunk {
		chunk := ids[start:min(start+inChunk, len(ids))]
		page, err := readPages[library.CodeRow](ctx, s, "library_codes", codeColumns, "code", url.Values{"game_id": {"in.(" + strings.Join(chunk, ",") + ")"}})
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
	}
	return all, nil
}

// heldTables name a game something holds: a copy on a shelf (sold or not),
// a saved game, a barcode report, a price point of its history.
var heldTables = []string{"collection_items", "saved_games", "barcode_reports", "price_points"}

// HeldGames returns which of ids a shelf, a saved list, a barcode report or
// a price history names, read with the service role, which sees every
// person's rows.
func (s *Supabase) HeldGames(ctx context.Context, ids []string) (map[string]bool, error) {
	type ref struct {
		GameID string `json:"game_id"`
	}
	held := map[string]bool{}
	for _, table := range heldTables {
		rows, err := readIn[ref](ctx, s, table, "game_id", "game_id", ids)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			held[r.GameID] = true
		}
	}
	return held, nil
}

// DeleteLibraryGames removes the games among ids that are not the catalog's,
// a chunk per request, and returns how many went, those of the chunks before
// a failure included. An empty list sends nothing, so the filter is never
// left open.
func (s *Supabase) DeleteLibraryGames(ctx context.Context, ids []string) (int, error) {
	deleted := 0
	for start := 0; start < len(ids); start += inChunk {
		chunk := ids[start:min(start+inChunk, len(ids))]
		q := url.Values{
			"id":         {"in.(" + strings.Join(chunk, ",") + ")"},
			"in_catalog": {"eq.false"},
			"select":     {"id"},
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodDelete, s.baseURL+"/rest/v1/library_games?"+q.Encode(), nil)
		if err != nil {
			return deleted, err
		}
		s.authorize(req)
		req.Header.Set("Prefer", "return=representation")
		var gone []struct {
			ID string `json:"id"`
		}
		if err := s.do(req, &gone); err != nil {
			return deleted, fmt.Errorf("delete library_games %d-%d of %d: %w", start, start+len(chunk), len(ids), err)
		}
		deleted += len(gone)
	}
	return deleted, nil
}

// LibraryCodesFrom returns every code the given sources gave, in code
// order, a page at a time: the codes a rebuild of the library must not
// take from the catalog, a scan or a checked report.
func (s *Supabase) LibraryCodesFrom(ctx context.Context, sources ...string) ([]library.CodeRow, error) {
	return readPages[library.CodeRow](ctx, s, "library_codes", codeColumns, "code", url.Values{"source": {"in.(" + strings.Join(sources, ",") + ")"}})
}

// readIn reads the rows whose column is one of values, a chunk of values
// per request.
func readIn[T any](ctx context.Context, s *Supabase, table, columns, column string, values []string) ([]T, error) {
	var all []T
	for start := 0; start < len(values); start += inChunk {
		chunk := values[start:min(start+inChunk, len(values))]
		page, err := readPages[T](ctx, s, table, columns, column, url.Values{column: {"in.(" + strings.Join(chunk, ",") + ")"}})
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
	}
	return all, nil
}

// readPages reads every row the filter selects, ordered by key so pages
// never overlap, until an empty page, as Points does.
func readPages[T any](ctx context.Context, s *Supabase, table, columns, key string, filter url.Values) ([]T, error) {
	var all []T
	for offset := 0; ; offset += s.pageSize {
		q := url.Values{
			"select": {columns},
			"order":  {key + ".asc"},
			"limit":  {fmt.Sprint(s.pageSize)},
			"offset": {fmt.Sprint(offset)},
		}
		for k, v := range filter {
			q[k] = v
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.baseURL+"/rest/v1/"+table+"?"+q.Encode(), nil)
		if err != nil {
			return nil, err
		}
		s.authorize(req)
		var page []T
		if err := s.do(req, &page); err != nil {
			return nil, fmt.Errorf("read %s at offset %d: %w", table, offset, err)
		}
		if len(page) == 0 {
			return all, nil
		}
		all = append(all, page...)
	}
}
