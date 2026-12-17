// Package supabase holds the SQL migrations, applied by hand in the Supabase
// SQL editor. These tests read them without a database: they hold each
// migration to the rules that keep the library's barcodes closed, which a
// typo would otherwise only reveal once the API serves a table to anyone.
// supabase/tests/run.sh executes them against a local Postgres.
package supabase

import (
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/rflpazini/retroheat/internal/library"
)

func readMigration(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile("migrations/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// sqlOnly drops comments and lowercases, so the rules read the statements
// and not the prose around them.
func sqlOnly(src string) string {
	var b strings.Builder
	for _, line := range strings.Split(src, "\n") {
		if i := strings.Index(line, "--"); i >= 0 {
			line = line[:i]
		}
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return strings.ToLower(b.String())
}

const library0009 = "0009_library.sql"

var (
	createTable    = regexp.MustCompile(`create table public\.(\w+)`)
	createFunction = regexp.MustCompile(`(?s)create function public\.(\w+)\(([^)]*)\)(.*?)\$\$`)
	ws             = regexp.MustCompile(`\s+`)
)

// The tables hold every barcode: RLS on with no policy, and no privilege for
// the roles the site's keys carry, so the REST API serves none of them.
func TestTheLibraryTablesAreClosed(t *testing.T) {
	t.Parallel()
	sql := sqlOnly(readMigration(t, library0009))
	var tables []string
	for _, m := range createTable.FindAllStringSubmatch(sql, -1) {
		tables = append(tables, m[1])
	}
	want := []string{"library_games", "library_codes", "barcode_lookups", "barcode_misses"}
	if !slices.Equal(tables, want) {
		t.Fatalf("tables = %v, want %v", tables, want)
	}
	flat := ws.ReplaceAllString(sql, " ")
	for _, table := range tables {
		if !strings.Contains(flat, "alter table public."+table+" enable row level security;") {
			t.Errorf("%s: row level security is not enabled", table)
		}
		if regexp.MustCompile(`create policy [^;]* on public\.` + table + `\b`).MatchString(flat) {
			t.Errorf("%s: has a policy; the tables are for the service role only", table)
		}
	}
	revoke := regexp.MustCompile(`revoke all on table ([^;]*) from public, anon, authenticated;`).FindStringSubmatch(flat)
	if revoke == nil {
		t.Fatal("no revoke of the tables from public, anon and authenticated")
	}
	for _, table := range tables {
		if !strings.Contains(revoke[1], "public."+table) {
			t.Errorf("%s: privileges not revoked from the API roles", table)
		}
	}
}

// Each function runs as its owner with an empty search path, and only the
// roles named here may call it: Supabase grants every new function in public
// to anon and authenticated, so revoking from public alone is not enough.
func TestTheLibraryFunctionsAreGrantedOnlyAsTheContractSays(t *testing.T) {
	t.Parallel()
	sql := sqlOnly(readMigration(t, library0009))
	flat := ws.ReplaceAllString(sql, " ")
	want := map[string]struct {
		args     string
		stable   bool
		grantees string
	}{
		"lookup_barcode": {"text", false, "authenticated"},
		"search_games":   {"text, text, integer", true, "anon, authenticated"},
		"games_by_ids":   {"text[]", true, "anon, authenticated"},
	}
	seen := map[string]bool{}
	for _, m := range createFunction.FindAllStringSubmatch(sql, -1) {
		name, head := m[1], ws.ReplaceAllString(m[3], " ")
		w, ok := want[name]
		if !ok {
			t.Errorf("unexpected function %s", name)
			continue
		}
		seen[name] = true
		if !strings.Contains(head, "security definer") || !strings.Contains(head, "set search_path = ''") {
			t.Errorf("%s: must be security definer with an empty search_path", name)
		}
		if stable := strings.Contains(head, " stable "); stable != w.stable {
			t.Errorf("%s: stable = %v, want %v", name, stable, w.stable)
		}
		sig := "public." + name + "(" + w.args + ")"
		revoke := strings.Index(flat, "revoke execute on function "+sig+" from public, anon, authenticated;")
		grant := strings.Index(flat, "grant execute on function "+sig+" to "+w.grantees+";")
		switch {
		case revoke < 0:
			t.Errorf("%s: execute not revoked from public, anon and authenticated", name)
		case grant < 0:
			t.Errorf("%s: not granted to exactly %s", name, w.grantees)
		case grant < revoke:
			t.Errorf("%s: granted before the revoke", name)
		}
		if n := strings.Count(flat, "grant execute on function "+sig); n != 1 {
			t.Errorf("%s: %d grants, want 1", name, n)
		}
	}
	if len(seen) != len(want) {
		t.Errorf("functions = %v, want %v", seen, want)
	}
}

// The checks mirror the Go code that fills the tables, so a push never meets
// a row the database refuses, and the limits the contract sets.
func TestTheLibraryChecksMirrorTheGoCode(t *testing.T) {
	t.Parallel()
	flat := ws.ReplaceAllString(sqlOnly(readMigration(t, library0009)), " ")
	for _, want := range []string{
		"id text primary key check (id ~ '^[a-z0-9][a-z0-9-]*$' and length(id) <= " + strconv.Itoa(library.MaxIDLength) + ")",
		"code text primary key check (code ~ '^[0-9]{13}$')",
		"references public.library_games (id) on update cascade",
		"region text check (region in ('ntsc-u', 'ntsc-j', 'pal'))",
		"source text not null check (source in (" + quoted(library.CodeSources) + "))",
		"create index library_codes_game_id on public.library_codes (game_id);",
		"primary key (user_id, day)",
		"if used > " + strconv.Itoa(library.LookupsPerDay) + " then raise exception 'barcode lookup limit reached';",
		"raise exception 'sign in to look up barcodes';",
		"if cardinality(p_ids) > " + strconv.Itoa(library.GamesPerCall) + " then",
		"least(coalesce(p_limit, 20), 50)",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("0009 lacks %q", want)
		}
	}
}

// $$ bodies come in pairs and every statement ends: a migration pasted into
// the SQL editor half-closed would apply only in part.
func TestEveryMigrationIsWellFormed(t *testing.T) {
	t.Parallel()
	entries, err := os.ReadDir("migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		sql := sqlOnly(readMigration(t, e.Name()))
		if n := strings.Count(sql, "$$"); n%2 != 0 {
			t.Errorf("%s: %d $$ markers", e.Name(), n)
		}
		if strings.Count(sql, "(") != strings.Count(sql, ")") {
			t.Errorf("%s: unbalanced parentheses", e.Name())
		}
		if last := strings.TrimSpace(sql); !strings.HasSuffix(last, ";") {
			t.Errorf("%s: the last statement does not end", e.Name())
		}
	}
}

func quoted(values []string) string {
	q := make([]string, len(values))
	for i, v := range values {
		q[i] = "'" + v + "'"
	}
	return strings.Join(q, ", ")
}

const hunt0010 = "0010_hunt.sql"

// The hunt panel is invite-only: both tables keep RLS on, the API roles get
// back reading and nothing else, and the only doors are the two policies
// below. A stray grant here would let any signed-in visitor write listings
// or add themselves as a member.
func TestTheHuntTablesOpenOnlyToMembers(t *testing.T) {
	t.Parallel()
	sql := sqlOnly(readMigration(t, hunt0010))
	var tables []string
	for _, m := range createTable.FindAllStringSubmatch(sql, -1) {
		tables = append(tables, m[1])
	}
	want := []string{"hunt_members", "hunt_listings"}
	if !slices.Equal(tables, want) {
		t.Fatalf("tables = %v, want %v", tables, want)
	}
	flat := ws.ReplaceAllString(sql, " ")
	for _, table := range tables {
		if !strings.Contains(flat, "alter table public."+table+" enable row level security;") {
			t.Errorf("%s: row level security is not enabled", table)
		}
	}
	const tableList = "public.hunt_members, public.hunt_listings"
	revoke := strings.Index(flat, "revoke all on table "+tableList+" from public, anon, authenticated;")
	grant := strings.Index(flat, "grant select on table "+tableList+" to authenticated;")
	switch {
	case revoke < 0:
		t.Error("privileges not revoked from public, anon and authenticated")
	case grant < 0:
		t.Error("select not granted to authenticated")
	case grant < revoke:
		t.Error("select granted before the revoke")
	}
	// Every grant in the file, whatever its form ("on table x", "on x", "on
	// all tables in schema public"), is one of these two and nothing else.
	// CI runs only this test, not supabase/tests, so it must catch a stray
	// grant on its own.
	grants := regexp.MustCompile(`\bgrant\s[^;]*;`).FindAllString(flat, -1)
	wantGrants := []string{
		"grant select on table " + tableList + " to authenticated;",
		"grant execute on function public.is_hunter() to authenticated;",
	}
	if !slices.Equal(grants, wantGrants) {
		t.Errorf("grants = %q, want only %q", grants, wantGrants)
	}
	for _, banned := range []string{"disable row level security", "alter default privileges"} {
		if strings.Contains(flat, banned) {
			t.Errorf("the migration must not %s", banned)
		}
	}
	// Realtime sends a delete to every subscriber, member or not, so the
	// collector, the only writer, must not be able to delete a listing.
	if !strings.Contains(flat, "revoke delete, truncate on table public.hunt_listings from service_role;") {
		t.Error("delete and truncate on hunt_listings not revoked from service_role")
	}
	policies := regexp.MustCompile(`create policy "[^"]*" on public\.(\w+) for (\w+) using \(([^;]*)\);`).FindAllStringSubmatch(flat, -1)
	wantPolicies := [][3]string{
		{"hunt_members", "select", "auth.uid() = user_id"},
		{"hunt_listings", "select", "(select public.is_hunter())"},
	}
	if len(policies) != len(wantPolicies) || strings.Count(flat, "create policy") != len(wantPolicies) {
		t.Fatalf("policies = %v, want %v", policies, wantPolicies)
	}
	for i, p := range policies {
		if got := [3]string{p[1], p[2], p[3]}; got != wantPolicies[i] {
			t.Errorf("policy %d = %v, want %v", i, got, wantPolicies[i])
		}
	}
	m := createFunction.FindAllStringSubmatch(sql, -1)
	if len(m) != 1 || m[0][1] != "is_hunter" || m[0][2] != "" {
		t.Fatalf("functions = %v, want only is_hunter()", m)
	}
	head := ws.ReplaceAllString(m[0][3], " ")
	if !strings.Contains(head, " stable security definer set search_path = ''") {
		t.Errorf("is_hunter: must be stable security definer with an empty search_path, got %q", head)
	}
	fnRevoke := strings.Index(flat, "revoke execute on function public.is_hunter() from public, anon, authenticated;")
	fnGrant := strings.Index(flat, "grant execute on function public.is_hunter() to authenticated;")
	if fnRevoke < 0 || fnGrant < fnRevoke {
		t.Error("is_hunter: execute must be revoked from every API role, then granted to authenticated only")
	}
	if !strings.Contains(flat, "alter publication supabase_realtime add table public.hunt_listings;") {
		t.Error("hunt_listings is not in the realtime publication")
	}
}
