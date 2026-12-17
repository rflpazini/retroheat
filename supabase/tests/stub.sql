-- The parts of a Supabase project the migrations rely on, for a plain
-- Postgres in a container (run.sh). Never apply this to the real project.
--
-- The default privileges are the point: Supabase grants every new table and
-- function in public to anon and authenticated, and a migration that forgets
-- to take them back passes on a bare Postgres while it leaks on Supabase.

create role anon nologin noinherit;
create role authenticated nologin noinherit;
create role service_role nologin noinherit bypassrls;

create schema auth;
create schema extensions;

create table auth.users (
  id    uuid primary key,
  email text
);

-- As Supabase reads it: the signed-in person's id from the request's JWT.
create function auth.uid() returns uuid language sql stable as $$
  select coalesce(
    nullif(current_setting('request.jwt.claim.sub', true), ''),
    (nullif(current_setting('request.jwt.claims', true), '')::jsonb ->> 'sub')
  )::uuid
$$;

grant usage on schema public, auth, extensions to anon, authenticated, service_role;
grant execute on function auth.uid() to anon, authenticated, service_role;

alter default privileges in schema public grant all on tables to anon, authenticated, service_role;
alter default privileges in schema public grant all on functions to anon, authenticated, service_role;
alter default privileges in schema public grant all on sequences to anon, authenticated, service_role;

-- Supabase creates this publication for Realtime; 0010 adds a table to it.
create publication supabase_realtime;
