-- RetroHeat: the hunt panel, open only to the people the owner lets in.
--
-- Apply after 0009. A private collector outside this repository reads
-- Brazilian marketplaces and writes what it finds here with the service
-- role; the site shows it on /caca to members and to nobody else.
-- supabase/tests/0010_hunt_test.sql checks it (run it in the SQL editor
-- after applying; it rolls itself back).
--
-- There is no sign-up. Membership is a row in hunt_members that only the
-- owner adds, from the SQL editor:
--
--   insert into public.hunt_members (user_id)
--   select id from auth.users where email = '...';
--
-- A listing row keeps the listing and nothing about the person selling it:
-- no name, profile, phone or address, and no copy of the photos.

create table public.hunt_members (
  user_id  uuid        primary key references auth.users (id) on delete cascade,
  added_at timestamptz not null default now()
);

create table public.hunt_listings (
  -- '<source>:<the marketplace's own id>', so a re-seen listing updates its row.
  id            text        primary key check (id ~ '^[a-z]+:[A-Za-z0-9_-]{1,64}$'),
  source        text        not null check (source in ('olx', 'enjoei', 'mercadolivre', 'facebook')),
  url           text        not null check (url ~ '^https://' and length(url) <= 500),
  title         text        not null check (btrim(title) <> '' and char_length(title) <= 300),
  price_cents   integer     check (price_cents between 0 and 100000000),
  state         text        check (state ~ '^[A-Z]{2}$'),
  city          text        check (char_length(city) <= 80),
  posted_at     timestamptz,
  first_seen_at timestamptz not null default now(),
  last_seen_at  timestamptz not null default now(),
  -- What the collector made of the title. Platforms follow the catalog's
  -- rule. Game ids are the catalog's ids as the collector matched them; only
  -- their number is checked here, and an id the site does not know links to
  -- its "not found" page.
  platform      text        check (platform ~ '^[a-z0-9]+$'),
  kind          text        not null default 'unknown'
                            check (kind in ('game', 'console', 'accessory', 'lot', 'unknown')),
  authenticity  text        not null default 'unknown'
                            check (authenticity in ('original', 'copy', 'unknown')),
  game_ids      text[]      not null default '{}'
                            check (cardinality(game_ids) <= 50),
  -- The yardstick the price was held against, in centavos, and how far below
  -- it the listing sits (negative when it is above).
  ref_cents     integer     check (ref_cents between 0 and 100000000),
  discount_pct  smallint    check (discount_pct between -1000 and 100),
  -- Short reasons the panel prints under a listing, e.g. 'copy:paralelo'.
  reasons       text[]      not null default '{}'
                            check (cardinality(reasons) <= 20),
  -- The marketplace's own thumbnail, linked, never stored.
  thumb_url     text        check (thumb_url ~ '^https://' and length(thumb_url) <= 500),
  active        boolean     not null default true
);

-- Retired listings stay in the table (see the revoke below), so the index
-- covers only the ones the panel reads.
create index hunt_listings_active_first_seen on public.hunt_listings (first_seen_at desc)
  where active;

alter table public.hunt_members  enable row level security;
alter table public.hunt_listings enable row level security;

-- Supabase grants every new table in public to anon and authenticated; the
-- API roles get back exactly one thing, reading, and the policies narrow it.
revoke all on table public.hunt_members, public.hunt_listings from public, anon, authenticated;
grant select on table public.hunt_members, public.hunt_listings to authenticated;

-- A listing is never deleted: the collector retires it with active = false.
-- Realtime does not hold a delete to the select policy (Supabase documents
-- that a delete carries only the key and goes to every subscriber of the
-- table), so a delete would hand the listing's id to any signed-in visitor
-- listening. Taking delete and truncate from the service role makes that a
-- rule of the database, not a habit of the collector; the owner can still
-- clean up from the SQL editor.
revoke delete, truncate on table public.hunt_listings from service_role;

-- The site asks "am I a member?" by reading its own row: nobody sees who else is.
create policy "hunt members: select own" on public.hunt_members
  for select using (auth.uid() = user_id);

-- Runs as the owner so the listings policy can consult hunt_members without
-- handing members a view of that table.
create function public.is_hunter() returns boolean
language sql stable security definer set search_path = '' as $$
  select exists (select 1 from public.hunt_members where user_id = auth.uid())
$$;
revoke execute on function public.is_hunter() from public, anon, authenticated;
grant execute on function public.is_hunter() to authenticated;

-- Wrapped in a select so Postgres asks once per query, not once per row.
create policy "hunt listings: select if member" on public.hunt_listings
  for select using ((select public.is_hunter()));

-- The panel updates live. Realtime checks the policy above for each insert
-- and update and each subscriber, so a non-member's subscription receives
-- none of them; deletes, the exception, cannot happen (see above).
alter publication supabase_realtime add table public.hunt_listings;
