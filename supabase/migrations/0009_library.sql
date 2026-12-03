-- RetroHeat: the game library, and the only place barcodes live.
--
-- Apply after 0008, before deploying the site version that asks the database
-- for barcodes; until then the site scans from data/barcodes.json as before.
-- supabase/tests/0009_library_test.sql checks it (run it in the SQL editor
-- after applying; it rolls itself back). Limits mirror internal/library
-- (db.go, file.go) and web/src/lib/library.ts.
--
-- The owner's rule: barcode numbers are never published. No file in the
-- repository or on the site lists them. The four tables below are closed:
-- row-level security is on with no policy, and the roles the site's keys
-- carry (anon, authenticated) hold no privilege on them, so nobody can page
-- through them over the REST API. Only the service role (cmd/library,
-- cmd/scans, the collector) reads and writes them. People reach them through
-- the functions at the end: one code at a time, signed in, counted per day;
-- and games, which are public facts, by title or by id, never with a code.

-- unaccent lets a search for "pokemon" find "Pokémon". Supabase keeps
-- extensions in their own schema; if unaccent was installed elsewhere
-- before, search_games below fails to create, loudly, and should be pointed
-- at that schema.
create extension if not exists unaccent with schema extensions;

-- Every game the scanner can name: the catalog's (in_catalog, under the
-- catalog's id) and the library's. Shelves hold these ids, so a game is
-- never deleted, and its id follows the catalog's rule (0001).
create table public.library_games (
  id         text        primary key check (id ~ '^[a-z0-9][a-z0-9-]*$' and length(id) <= 120),
  title      text        not null check (btrim(title) <> ''),
  -- Not limited to the catalog's platforms: the library may run ahead.
  platform   text        not null check (platform ~ '^[a-z0-9]+$'),
  -- The first region the game was released in, among the three the site
  -- knows; null when it was released in none of them (Korea, Brazil...).
  region     text        check (region in ('NTSC-U', 'NTSC-J', 'PAL')),
  year       integer     check (year between 1970 and 2035),
  in_catalog boolean     not null default false,
  updated_at timestamptz not null default now()
);

-- One code, one game. The region and serial are the ones printed on that
-- box, which may not be the game's; the variant is the catalog's edition
-- for a reprint's code, as barcodes.json and copies (0006) name it.
create table public.library_codes (
  code       text        primary key check (code ~ '^[0-9]{13}$'),
  game_id    text        not null references public.library_games (id) on update cascade,
  region     text        check (region in ('NTSC-U', 'NTSC-J', 'PAL')),
  serial     text,
  variant    text        check (variant in ('black-label', 'greatest-hits', 'players-choice', 'platinum')),
  -- Who said so, in the order a code is trusted (internal/library/db.go).
  source     text        not null check (source in ('catalog', 'scan', 'redump', 'vgcollect', 'madb', 'report')),
  updated_at timestamptz not null default now()
);

create index library_codes_game_id on public.library_codes (game_id);

-- How many codes each person looked up each day, so a script with a
-- person's token cannot walk the codes one by one.
create table public.barcode_lookups (
  user_id uuid    not null references auth.users (id) on delete cascade,
  day     date    not null,
  n       integer not null default 0,
  primary key (user_id, day)
);

-- A code eBay could not place, and when cmd/scans last asked, so the job
-- waits before spending calls on it again. It took the place of
-- data/scanned.json's unresolved entries, which published the code.
create table public.barcode_misses (
  code    text primary key check (code ~ '^[0-9]{13}$'),
  checked date not null,
  reason  text
);

alter table public.library_games   enable row level security;
alter table public.library_codes   enable row level security;
alter table public.barcode_lookups enable row level security;
alter table public.barcode_misses  enable row level security;

-- Supabase grants every new table in public to anon and authenticated; RLS
-- without a policy already hides the rows, and this takes the grant back so
-- not even the columns are reachable.
revoke all on table public.library_games, public.library_codes, public.barcode_lookups, public.barcode_misses
  from public, anon, authenticated;

-- What a scanned code is: the game, and the box. Signed-in people only, at
-- most 3000 codes a day each (a shelf scanned in one go is a few hundred).
-- Volatile, as it counts the call. A raised limit rolls the count back, so
-- the day stays at the limit.
create function public.lookup_barcode(p_code text)
returns table (
  code text, game_id text, title text, platform text, game_region text,
  region text, serial text, variant text
)
language plpgsql volatile security definer set search_path = '' as $$
#variable_conflict use_column
declare
  uid  uuid := auth.uid();
  used integer;
begin
  if uid is null then
    raise exception 'sign in to look up barcodes';
  end if;
  if p_code is null or p_code !~ '^[0-9]{13}$' then
    raise exception 'a barcode is 13 digits';
  end if;
  insert into public.barcode_lookups as l (user_id, day, n) values (uid, current_date, 1)
    on conflict (user_id, day) do update set n = l.n + 1
    returning l.n into used;
  if used > 3000 then
    raise exception 'barcode lookup limit reached';
  end if;
  return query
    select c.code, c.game_id, g.title, g.platform, g.region, c.region, c.serial, c.variant
      from public.library_codes c
      join public.library_games g on g.id = c.game_id
     where c.code = p_code;
end;
$$;

-- Games whose title holds every word typed, for pairing a box by hand:
-- case, accents and punctuation ignored, at least 2 characters, at most 50
-- games, the catalog's first, then the closest titles. Never a code.
create function public.search_games(p_query text, p_platform text default null, p_limit integer default 20)
returns table (id text, title text, platform text, region text, year integer, in_catalog boolean)
language sql stable security definer set search_path = '' as $$
  with q as (
    select btrim(regexp_replace(regexp_replace(
             lower(extensions.unaccent('extensions.unaccent'::regdictionary, coalesce(p_query, ''))),
             '[''’]', '', 'g'), '[^a-z0-9]+', ' ', 'g')) as norm
  )
  select g.id, g.title, g.platform, g.region, g.year, g.in_catalog
    from q, public.library_games g
   cross join lateral (
     select btrim(regexp_replace(regexp_replace(
              lower(extensions.unaccent('extensions.unaccent'::regdictionary, g.title)),
              '[''’]', '', 'g'), '[^a-z0-9]+', ' ', 'g')) as norm
   ) t
   where length(q.norm) >= 2
     and (p_platform is null or g.platform = p_platform)
     and not exists (
       select 1 from unnest(string_to_array(q.norm, ' ')) as w(word)
        where strpos(t.norm, w.word) = 0
     )
   order by g.in_catalog desc, (t.norm = q.norm) desc, starts_with(t.norm, q.norm) desc,
            length(t.norm), g.title, g.id
   limit greatest(1, least(coalesce(p_limit, 20), 50));
$$;

-- Games by id, for shelves holding a game catalog.json does not carry; read
-- anonymously by public shelves. At most 500 ids a call. Never a code.
create function public.games_by_ids(p_ids text[])
returns table (id text, title text, platform text, region text, year integer, in_catalog boolean)
language plpgsql stable security definer set search_path = '' as $$
#variable_conflict use_column
begin
  if cardinality(p_ids) > 500 then
    raise exception 'at most 500 games at a time';
  end if;
  return query
    select g.id, g.title, g.platform, g.region, g.year, g.in_catalog
      from public.library_games g
     where g.id = any (p_ids)
     order by g.id;
end;
$$;

-- Supabase grants every new function in public to anon and authenticated
-- as well as to public, so all three are revoked before the intended grants.
revoke execute on function public.lookup_barcode(text) from public, anon, authenticated;
revoke execute on function public.search_games(text, text, integer) from public, anon, authenticated;
revoke execute on function public.games_by_ids(text[]) from public, anon, authenticated;

grant execute on function public.lookup_barcode(text) to authenticated;
grant execute on function public.search_games(text, text, integer) to anon, authenticated;
grant execute on function public.games_by_ids(text[]) to anon, authenticated;
