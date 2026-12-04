-- Checks 0009_library.sql in a database: the tables stay closed to the
-- site's roles, the functions answer as the contract says, and the limits
-- hold. Everything runs in one transaction that is rolled back, so it can
-- run in the Supabase SQL editor right after applying 0009 (as postgres)
-- or locally with supabase/tests/run.sh. The first failed check stops it
-- with "FAIL: ..."; reaching the end prints "0009 library: all checks passed".
--
-- The codes are made up: 20xxxxxxxxxxx is the range shops number their own
-- goods with, never printed on a retail box.

begin;

-- Fixtures, as the owner.
insert into auth.users (id) values ('00000000-0000-4000-8000-000000000001');

insert into public.library_games (id, title, platform, region, year, in_catalog) values
  ('test-legend-ocarina-n64', 'The Légend of Testing: Ocarina', 'n64', 'NTSC-U', 1998, true),
  ('test-legend-two-n64',     'Legend of Testing II',           'n64', 'NTSC-J', null, false),
  ('test-another-game-ps2',   'Another Test Game',              'ps2', null,     null, false);

insert into public.library_codes (code, game_id, region, serial, variant, source) values
  ('2000000000001', 'test-legend-ocarina-n64', 'PAL', 'NUS-NZLP-EUR', null,            'redump'),
  ('2000000000002', 'test-another-game-ps2',   null,  null,           'greatest-hits', 'catalog');

-- 1. Nobody but the service role reaches the tables.
set local role anon;
do $$
declare t text;
begin
  foreach t in array array['library_games', 'library_codes', 'barcode_lookups', 'barcode_misses'] loop
    begin
      execute format('select 1 from public.%I limit 1', t);
      raise exception 'FAIL: anon reads %', t;
    exception when insufficient_privilege then null;
    end;
  end loop;
  begin
    insert into public.library_codes (code, game_id, source) values ('2000000000003', 'test-another-game-ps2', 'scan');
    raise exception 'FAIL: anon writes library_codes';
  exception when insufficient_privilege then null;
  end;
  begin
    perform * from public.lookup_barcode('2000000000001');
    raise exception 'FAIL: anon looks up a barcode';
  exception when insufficient_privilege then null;
  end;
end $$;
reset role;

set local role authenticated;
set local request.jwt.claim.sub = '00000000-0000-4000-8000-000000000001';
do $$
declare t text;
begin
  foreach t in array array['library_games', 'library_codes', 'barcode_lookups', 'barcode_misses'] loop
    begin
      execute format('select 1 from public.%I limit 1', t);
      raise exception 'FAIL: a signed-in person reads %', t;
    exception when insufficient_privilege then null;
    end;
  end loop;
  begin
    update public.library_codes set game_id = 'test-legend-two-n64';
    raise exception 'FAIL: a signed-in person changes library_codes';
  exception when insufficient_privilege then null;
  end;
end $$;

-- 2. lookup_barcode: one code, one row, the box's own region.
do $$
declare r record; n integer;
begin
  select * into strict r from public.lookup_barcode('2000000000001');
  if r.game_id <> 'test-legend-ocarina-n64' or r.title <> 'The Légend of Testing: Ocarina' or r.platform <> 'n64'
     or r.game_region <> 'NTSC-U' or r.region <> 'PAL' or r.serial <> 'NUS-NZLP-EUR' or r.variant is not null
     or r.code <> '2000000000001' then
    raise exception 'FAIL: lookup_barcode returned %', r;
  end if;
  select * into strict r from public.lookup_barcode('2000000000002');
  if r.variant <> 'greatest-hits' or r.region is not null or r.game_region is not null then
    raise exception 'FAIL: lookup_barcode returned %', r;
  end if;
  select count(*) into n from public.lookup_barcode('2999999999999');
  if n <> 0 then
    raise exception 'FAIL: an unknown code returned % rows', n;
  end if;
  begin
    perform * from public.lookup_barcode('12345');
    raise exception 'FAIL: a malformed code was looked up';
  exception when raise_exception then
    if sqlerrm <> 'a barcode is 13 digits' then raise; end if;
  end;
end $$;
reset role;

-- Three lookups counted; the malformed one was refused before counting.
do $$
declare n integer;
begin
  select l.n into strict n from public.barcode_lookups l
   where l.user_id = '00000000-0000-4000-8000-000000000001' and l.day = current_date;
  if n <> 3 then
    raise exception 'FAIL: counted % lookups, want 3', n;
  end if;
end $$;

-- Signed in as a role, but without a person: refused.
set local role authenticated;
set local request.jwt.claim.sub = '';
do $$
begin
  perform * from public.lookup_barcode('2000000000001');
  raise exception 'FAIL: a lookup without a person';
exception when raise_exception then
  if sqlerrm <> 'sign in to look up barcodes' then raise; end if;
end $$;
reset role;

-- 3. The daily limit: the 3001st lookup is refused, and the day stays at 3000.
update public.barcode_lookups set n = 3000
 where user_id = '00000000-0000-4000-8000-000000000001' and day = current_date;
set local role authenticated;
set local request.jwt.claim.sub = '00000000-0000-4000-8000-000000000001';
do $$
begin
  perform * from public.lookup_barcode('2000000000001');
  raise exception 'FAIL: the limit let a lookup through';
exception when raise_exception then
  if sqlerrm <> 'barcode lookup limit reached' then raise; end if;
end $$;
reset role;
do $$
begin
  if (select n from public.barcode_lookups where user_id = '00000000-0000-4000-8000-000000000001' and day = current_date) <> 3000 then
    raise exception 'FAIL: a refused lookup was counted';
  end if;
end $$;

-- 4. search_games, anonymously: every word, accents and case ignored, the
-- catalog's games first, at least 2 characters, at most 50 games.
insert into public.library_games (id, title, platform)
select 'test-filler-' || i || '-ps2', 'Filler Test ' || i, 'ps2' from generate_series(1, 60) as i;

set local role anon;
do $$
declare ids text[]; n integer;
begin
  select array_agg(s.id order by ord) into ids
    from public.search_games('legend TESTING') with ordinality as s(id, title, platform, region, year, in_catalog, ord);
  if ids is distinct from array['test-legend-ocarina-n64', 'test-legend-two-n64'] then
    raise exception 'FAIL: search "legend TESTING" = %', ids;
  end if;
  select array_agg(s.id) into ids from public.search_games('ocarina légend') s;
  if ids is distinct from array['test-legend-ocarina-n64'] then
    raise exception 'FAIL: search "ocarina légend" = %', ids;
  end if;
  select count(*) into n from public.search_games(' a ');
  if n <> 0 then
    raise exception 'FAIL: a one-letter search returned % games', n;
  end if;
  select count(*) into n from public.search_games('test', 'n64');
  if n <> 2 then
    raise exception 'FAIL: search "test" on n64 returned % games', n;
  end if;
  select count(*) into n from public.search_games('test', null, 1000);
  if n <> 50 then
    raise exception 'FAIL: a limit of 1000 returned % games, want 50', n;
  end if;
  select count(*) into n from public.search_games('test', null, 0);
  if n <> 1 then
    raise exception 'FAIL: a limit of 0 returned % games, want 1', n;
  end if;
end $$;

-- 5. games_by_ids, anonymously: the games asked for, at most 500 ids.
do $$
declare ids text[];
begin
  select array_agg(g.id) into ids from public.games_by_ids(array['test-another-game-ps2', 'not-a-game-ps2']) g;
  if ids is distinct from array['test-another-game-ps2'] then
    raise exception 'FAIL: games_by_ids = %', ids;
  end if;
  begin
    perform * from public.games_by_ids(array(select 'id-' || i from generate_series(1, 501) as i));
    raise exception 'FAIL: 501 ids were read';
  exception when raise_exception then
    if sqlerrm <> 'at most 500 games at a time' then raise; end if;
  end;
end $$;
reset role;

-- 6. The checks refuse what the Go code never writes, and an id change
-- reaches the codes.
do $$
begin
  begin
    insert into public.library_codes (code, game_id, source) values ('123', 'test-another-game-ps2', 'scan');
    raise exception 'FAIL: a short code was stored';
  exception when check_violation then null;
  end;
  begin
    insert into public.library_codes (code, game_id, source) values ('2000000000004', 'not-a-game-ps2', 'scan');
    raise exception 'FAIL: a code of no game was stored';
  exception when foreign_key_violation then null;
  end;
  begin
    insert into public.library_codes (code, game_id, source) values ('2000000000005', 'test-another-game-ps2', 'ebay');
    raise exception 'FAIL: an unknown source was stored';
  exception when check_violation then null;
  end;
  begin
    insert into public.library_games (id, title, platform, region) values ('Bad Id', 'Bad', 'ps2', 'NTSC-K');
    raise exception 'FAIL: a bad id or region was stored';
  exception when check_violation then null;
  end;
  update public.library_games set id = 'test-another-game-renamed-ps2' where id = 'test-another-game-ps2';
  if (select game_id from public.library_codes where code = '2000000000002') <> 'test-another-game-renamed-ps2' then
    raise exception 'FAIL: a renamed game lost its code';
  end if;
end $$;

-- 7. The service role, which the jobs use, reads and writes.
set local role service_role;
do $$
begin
  if (select count(*) from public.library_codes where code like '200000000000%') <> 2 then
    raise exception 'FAIL: the service role cannot read the codes';
  end if;
  insert into public.barcode_misses (code, checked, reason) values ('2000000000009', current_date, 'no product');
end $$;
reset role;

select '0009 library: all checks passed' as result;

rollback;
