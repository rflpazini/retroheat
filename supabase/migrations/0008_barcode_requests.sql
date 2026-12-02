-- RetroHeat: boxes people scanned that the site did not know yet.
--
-- Apply after 0007. Until then the site still scans; an unknown box just is
-- not queued for a lookup. Limits mirror web/src/lib/barcode.ts.

-- A scan of an unknown code asks for it to be looked up. The scheduled job
-- (cmd/scans, with the service role) reads the queue, asks eBay's catalog
-- which product carries the code, and records the answer in
-- data/scanned.json, where every visitor's next scan of that box finds it.
-- The queue holds the code and when it was asked, never anything about the
-- person beyond the owner column every table here has; each person sees
-- only their own requests.
create table public.barcode_requests (
  user_id    uuid        not null default auth.uid() references auth.users (id) on delete cascade,
  code       text        not null check (code ~ '^[0-9]{13}$'),
  created_at timestamptz not null default now(),
  -- One request per person per code; scanning the box again changes nothing.
  primary key (user_id, code)
);

alter table public.barcode_requests enable row level security;

create policy "requests: select own" on public.barcode_requests
  for select using (auth.uid() = user_id);
create policy "requests: insert own" on public.barcode_requests
  for insert with check (auth.uid() = user_id);
create policy "requests: delete own" on public.barcode_requests
  for delete using (auth.uid() = user_id);

-- A ceiling per person, as on the other tables, so a script cannot fill the
-- queue and spend the day's eBay calls.
create function public.enforce_barcode_request_cap() returns trigger
language plpgsql security definer set search_path = '' as $$
declare
  n integer;
begin
  select count(*) into n from public.barcode_requests where user_id = new.user_id;
  if n >= 2000 then
    raise exception 'barcode request limit reached (2000 codes)';
  end if;
  return new;
end;
$$;

create trigger barcode_request_cap before insert on public.barcode_requests
  for each row execute function public.enforce_barcode_request_cap();
