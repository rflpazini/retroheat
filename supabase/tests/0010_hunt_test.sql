-- Checks 0010_hunt.sql in a database: only members read the listings, nobody
-- reads who the other members are, the API roles never write, and the rows
-- refuse malformed data. Everything runs in one transaction that is rolled
-- back, so it can run in the Supabase SQL editor right after applying 0010
-- (as postgres) or locally with supabase/tests/run.sh. The first failed
-- check stops it with "FAIL: ..."; reaching the end prints
-- "0010 hunt: all checks passed".

begin;

-- Fixtures, as the owner: two members and one signed-in outsider.
insert into auth.users (id) values
  ('00000000-0000-4000-8000-0000000000a1'),
  ('00000000-0000-4000-8000-0000000000a2'),
  ('00000000-0000-4000-8000-0000000000b1');
insert into public.hunt_members (user_id) values
  ('00000000-0000-4000-8000-0000000000a1'),
  ('00000000-0000-4000-8000-0000000000a2');
insert into public.hunt_listings (id, source, url, title, price_cents, state, city, platform, kind, authenticity, game_ids, reasons) values
  ('olx:1000000001', 'olx', 'https://sp.olx.com.br/anuncio-teste-1', 'Test Kart 64 original', 15000, 'SP', 'Campinas', 'n64', 'game', 'original', '{test-kart-n64}', '{}'),
  ('olx:1000000002', 'olx', 'https://rj.olx.com.br/anuncio-teste-2', 'Fita paralela 64', 3000, 'RJ', null, 'n64', 'game', 'copy', '{}', '{copy:paralela}');

-- 0. The grants themselves. A write blocked by RLS raises the same 42501 as
-- a write without a grant, so the checks below cannot tell a stray grant
-- from a missing one: only these can.
do $$
declare t text; p text; r text;
begin
  foreach t in array array['public.hunt_members', 'public.hunt_listings'] loop
    foreach r in array array['anon', 'authenticated'] loop
      foreach p in array array['INSERT', 'UPDATE', 'DELETE', 'TRUNCATE', 'REFERENCES', 'TRIGGER'] loop
        if has_table_privilege(r, t, p) then
          raise exception 'FAIL: % has % on %', r, p, t;
        end if;
      end loop;
    end loop;
    if has_table_privilege('anon', t, 'SELECT') then
      raise exception 'FAIL: anon has SELECT on %', t;
    end if;
    if not has_table_privilege('authenticated', t, 'SELECT') then
      raise exception 'FAIL: authenticated lacks SELECT on %', t;
    end if;
  end loop;
  if has_function_privilege('anon', 'public.is_hunter()', 'EXECUTE') then
    raise exception 'FAIL: anon can execute is_hunter';
  end if;
end $$;

-- 1. Signed out: nothing at all.
set local role anon;
do $$
declare t text;
begin
  foreach t in array array['hunt_members', 'hunt_listings'] loop
    begin
      execute format('select 1 from public.%I limit 1', t);
      raise exception 'FAIL: anon reads %', t;
    exception when insufficient_privilege then null;
    end;
  end loop;
  begin
    perform public.is_hunter();
    raise exception 'FAIL: anon calls is_hunter';
  exception when insufficient_privilege then null;
  end;
end $$;
reset role;

-- 2. Signed in, not a member: the panel is empty and the door stays shut.
set local role authenticated;
set local request.jwt.claim.sub = '00000000-0000-4000-8000-0000000000b1';
do $$
declare n integer;
begin
  if public.is_hunter() then
    raise exception 'FAIL: an outsider is a hunter';
  end if;
  select count(*) into n from public.hunt_listings;
  if n <> 0 then
    raise exception 'FAIL: an outsider reads % listings', n;
  end if;
  select count(*) into n from public.hunt_members;
  if n <> 0 then
    raise exception 'FAIL: an outsider reads % member rows', n;
  end if;
  begin
    insert into public.hunt_members (user_id) values ('00000000-0000-4000-8000-0000000000b1');
    raise exception 'FAIL: an outsider lets themselves in';
  exception when insufficient_privilege then null;
  end;
end $$;
reset role;

-- 3. A member: every listing, their own membership and nobody else's, and no writes.
set local role authenticated;
set local request.jwt.claim.sub = '00000000-0000-4000-8000-0000000000a1';
do $$
declare n integer;
begin
  if not public.is_hunter() then
    raise exception 'FAIL: a member is not a hunter';
  end if;
  select count(*) into n from public.hunt_listings;
  if n <> 2 then
    raise exception 'FAIL: a member reads % listings, want 2', n;
  end if;
  select count(*) into n from public.hunt_members;
  if n <> 1 then
    raise exception 'FAIL: a member reads % member rows, want only their own', n;
  end if;
  begin
    insert into public.hunt_listings (id, source, url, title) values ('olx:1000000003', 'olx', 'https://olx.com.br/x', 'x');
    raise exception 'FAIL: a member writes a listing';
  exception when insufficient_privilege then null;
  end;
  begin
    update public.hunt_listings set price_cents = 1;
    raise exception 'FAIL: a member changes a price';
  exception when insufficient_privilege then null;
  end;
  begin
    delete from public.hunt_listings;
    raise exception 'FAIL: a member deletes listings';
  exception when insufficient_privilege then null;
  end;
  begin
    delete from public.hunt_members where user_id = '00000000-0000-4000-8000-0000000000a2';
    raise exception 'FAIL: a member removes another member';
  exception when insufficient_privilege then null;
  end;
end $$;
reset role;

-- 4. The rows refuse what the site could not show.
do $$
declare bad text[] := array[
  $q$insert into public.hunt_listings (id, source, url, title) values ('olx 1', 'olx', 'https://olx.com.br/a', 'a')$q$,
  $q$insert into public.hunt_listings (id, source, url, title) values ('olx:2', 'olx', 'http://olx.com.br/a', 'a')$q$,
  $q$insert into public.hunt_listings (id, source, url, title) values ('ebay:3', 'ebay', 'https://ebay.com/a', 'a')$q$,
  $q$insert into public.hunt_listings (id, source, url, title, state) values ('olx:4', 'olx', 'https://olx.com.br/a', 'a', 'São Paulo')$q$,
  $q$insert into public.hunt_listings (id, source, url, title, authenticity) values ('olx:5', 'olx', 'https://olx.com.br/a', 'a', 'maybe')$q$,
  $q$insert into public.hunt_listings (id, source, url, title, price_cents) values ('olx:6', 'olx', 'https://olx.com.br/a', 'a', -1)$q$,
  $q$insert into public.hunt_listings (id, source, url, title) values ('olx:7', 'olx', 'https://olx.com.br/a', '  ')$q$
];
q text;
begin
  foreach q in array bad loop
    begin
      execute q;
      raise exception 'FAIL: accepted %', q;
    exception when check_violation then null;
    end;
  end loop;
end $$;

-- 5. The panel updates live.
do $$
begin
  if not exists (select 1 from pg_publication_tables
                  where pubname = 'supabase_realtime' and schemaname = 'public' and tablename = 'hunt_listings') then
    raise exception 'FAIL: hunt_listings is not in the realtime publication';
  end if;
end $$;

-- 6. The collector, as the service role: it writes and retires listings and
-- never deletes one, because a delete would reach non-members over Realtime.
do $$
declare p text;
begin
  foreach p in array array['SELECT', 'INSERT', 'UPDATE'] loop
    if not has_table_privilege('service_role', 'public.hunt_listings', p) then
      raise exception 'FAIL: service_role lacks % on hunt_listings', p;
    end if;
  end loop;
  foreach p in array array['DELETE', 'TRUNCATE'] loop
    if has_table_privilege('service_role', 'public.hunt_listings', p) then
      raise exception 'FAIL: service_role has % on hunt_listings', p;
    end if;
  end loop;
end $$;
set local role service_role;
insert into public.hunt_listings (id, source, url, title)
  values ('olx:1000000099', 'olx', 'https://sp.olx.com.br/anuncio-teste-99', 'Test retired listing');
update public.hunt_listings set active = false where id = 'olx:1000000099';
do $$
begin
  begin
    delete from public.hunt_listings where id = 'olx:1000000099';
    raise exception 'FAIL: the service role deleted a listing';
  exception when insufficient_privilege then null;
  end;
end $$;
reset role;

select '0010 hunt: all checks passed' as result;

rollback;
