-- RetroHeat: which release a copy is, when it is not the one its entry prices.
--
-- Apply after 0006, and before deploying the site version that offers a
-- copy's region: until then the new site still adds and edits copies, just
-- without a region or serial, since writes naming these columns go again
-- without them. Limits mirror web/src/lib/region.ts.

-- A catalog entry prices one release, NTSC-U unless it says otherwise. A copy
-- that is another (a PAL box, a Japanese disc) says so here, and the shelf
-- then shows its entry's price for reference without adding it to the total.
-- Null means the copy is the entry's own release, or nobody said.
--
-- The serial is the code printed on the spine and the disc (SLUS-20946,
-- SLES-52541, DOL-GM4J-JPN), uppercase, as web/src/lib/region.ts writes it.
-- Neither is shown on a shared shelf: the shelves view in 0005 names its
-- columns, and these are not among them.
alter table public.collection_items
  add column region text check (region in ('NTSC-U', 'NTSC-J', 'PAL')),
  add column serial text check (serial ~ '^[A-Z0-9][A-Z0-9-]{3,19}$');
