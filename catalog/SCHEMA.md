# Catalog format

Each platform has one file: `ps2.yaml`, `ps3.yaml`, `gamecube.yaml`,
`psp.yaml`, `vita.yaml`, `snes.yaml`, `n64.yaml`, `dreamcast.yaml`, `gb.yaml`,
`gbc.yaml`, `gba.yaml`. The Super Nintendo and the Super Famicom are one
platform, `snes`.
Keeping them separate keeps pull request diffs small.

```yaml
platform: ps2          # must match the filename's console
games:
  - id: silent-hill-2-ps2
    title: "Silent Hill 2"
    region: NTSC-U           # optional, defaults to NTSC-U
    variant: black-label     # optional, defaults to none
    igdb_id: 1904            # optional
    ebay:
      query: "Silent Hill 2 (ps2, \"playstation 2\")"
      negative: ["greatest hits", "hd collection", "silent hill 3"]
```

## Fields

| Field | Required | Notes |
| --- | --- | --- |
| `id` | yes | Lowercase slug, globally unique, must end in `-<platform>` |
| `title` | yes | Display name, proper capitalisation and punctuation |
| `region` | no | `NTSC-U`, `NTSC-J` or `PAL` |
| `variant` | no | `none`, `black-label`, `greatest-hits`, `players-choice`, `platinum` |
| `igdb_id` | no | Reserved for a future IGDB link-up; cover art comes from `info.cover_url` |
| `ebay.query` | yes | Search terms; **must name the platform** (see below for the Game Boy line) |
| `ebay.negative` | no | Terms that disqualify a listing |
| `ebay.require` | no | Words every listing must contain (see below) |
| `shelf_only` | no | `true` for a game kept so shelves can hold it: priced weekly, never on a trending board; see below |

Parsing is strict: an unknown key fails CI rather than being ignored, so a typo
in a pull request is caught immediately. That includes `barcodes` and
`ebay.gtin`: barcodes live only in the database, never in this directory (see
Barcodes below).

### Naming the platform in a query

eBay's search matches words, so a query has to name the console the way its
sellers do, in every spelling they use. Game Boy sellers are the clearest case:
the same cartridge is listed as "Game Boy", "Gameboy", "GBA" or "Game Boy
Advance".
eBay accepts a group of alternatives in parentheses, separated by commas, so
the Game Boy files end every query with the group for their console:

```yaml
query: "Metroid Fusion (gba, \"game boy advance\", \"gameboy advance\")"
```

Measured on 15 September 2026, that group returned the 200-listing page cap
for Metroid Fusion where the plain phrase "Game Boy Advance" returned 154 and
"Gameboy Advance" 37. Use `(gameboy, "game boy")` for `gb.yaml` and
`(gbc, "game boy color", "gameboy color")` for `gbc.yaml`.

The same group matters wherever sellers spell a console two ways, because of
how eBay reads a query with an exclusion in it. A plain `Banjo-Kazooie N64`
also returns listings that only say "Nintendo 64"; add one negative and eBay
matches every word literally, so those listings vanish. Measured on 7 October
2026 with the same negatives on both sides: `Demon's Souls PS3` returned 60
listings and `Demon's Souls (ps3, "playstation 3")` 85, Folklore 73 against
104; across 31 PlayStation 2 entries the group raised the listings found from
828 to 1,156 and brought three thin games up to a price. Entries added since
then end in `(ps2, "playstation 2")`, `(ps3, "playstation 3")` or
`(n64, "nintendo 64")` where sellers commonly use the long name.

The older entries were measured the same way on 8 October 2026, every one
against the same morning's run. Every Nintendo 64 entry gained (kept listings
7,015 to 8,142) and moved to the group. PlayStation 2 entries whose search
returned fewer than the 200-listing page gained 35% (125 entries, 4,242 to
5,732) and moved; the 46 that already filled the page lost 6%, since the group
only reshuffles a full page, and they keep `PS2` alone. GameCube, PSP and Vita
changed by under 2% either way and keep the plain form; new entries for them
may use `(gamecube, "game cube")`, `(psp, "playstation portable")` and
`(vita, psvita)`, which one Vita entry needed for a seller who wrote "PSVITA".
Dreamcast sellers write the name one way.

Super Nintendo entries end in `(snes, "super nintendo")`, the short and the
long name, the way the N64 group is built. Unlike the groups above it has not
been measured against a plain query yet: the first entries were written
without eBay credentials, so audit them before trusting a thin price. Super
Famicom listings ("super famicom", "sfc") are Japanese cartridges, so a North
American or PAL entry drops them even when the seller never writes "Japan";
leave them out of the group. The SNES Classic Edition and the reproduction
carts sold under every famous title belong in `negative` (`"snes classic"`,
`"classic edition"`, `"repro"`, `"reproduction"`), and so does the NES name,
but only inside a phrase: `"nes"` alone would also exclude every listing that
says "Super NES".

Keep the words before the group few and spelled the way every seller spells
them. "Beyond Good and Evil GameCube" with an exclusion misses every listing
that says "Beyond Good & Evil", and a roman numeral misses the sellers who
write the digit; a group covers both, `Lost Kingdoms (ii, 2)`. A game the
first search cannot price gets a second, wider one with the same words and no
exclusions or groups, so a thin game still has a chance, but a precise first
query is cheaper and cleaner.

### Requiring a word

A listing counts as the game when half the title's words appear in it, which
is wrong for a game whose title is another game's plus one word: "Soul
Sacrifice Delta" shares two of its three words with "Soul Sacrifice", and no
exclusion can remove the original without removing the game. Name the word in
`require`, matched as a whole word like the exclusions:

```yaml
    ebay:
      query: "Soul Sacrifice Delta (vita, psvita)"
      require: ["delta"]
```

Two things are particular to PlayStation 3. eBay reads the 3 in "PlayStation
3" as the 3 in a title, so a search for `Resistance 3 PS3` came back with 148
listings of the first two games out of 200; the collector drops them, but they
crowd the page, so a third game in a series should name the earlier ones in
`negative` (`"fall of man"`, `"resistance 2"`). And the search also returns
the same title on other consoles (`Demon's Souls` for PS5, `NCAA Football 14`
for Xbox 360), so a game that exists elsewhere takes `"xbox"`, `"ps4"` or
`"ps5"` as negatives.

## Adding a game

1. Pick the platform file and add an entry in the shape above.
2. Make the query specific enough to exclude sequels, collections, remasters and
   other platforms. That is what `negative` is for.
3. Run the checks:

   ```bash
   go test ./internal/catalog/
   ```

4. If you have eBay credentials, see what your query actually returns:

   ```bash
   go run ./cmd/collector -audit -platforms ps2 | grep -A20 your-game-id
   ```

   Every line shows how a listing was bucketed. If you see the wrong game, or a
   pile of `reject:` lines, tighten the query.

## Editorial info

The optional `info` block is what fills the game page: the specs table, the
"did you know" note, and the window that answers why a game costs what it does.

```yaml
  - id: jet-force-gemini-n64
    title: "Jet Force Gemini"
    info:
      developer: "Rare"
      publisher: "Nintendo"
      year: 1999
      genre: "Third-person shooter"
      cover_url: "https://…"   # optional; https only
      about: "One or two factual sentences about the game."
      about_url: "https://en.wikipedia.org/wiki/…"   # where `about` came from
      trivia: "One genuinely interesting fact about the release."
      why: "Why collectors chase it: print run, cancellation, licensing, hype."
    ebay:
      query: "Jet Force Gemini N64"
```

Every field is optional and the page adapts to what is present. Keep `trivia`
to one fact you can source, and keep `why` about supply and demand — a short
print run, a delisted digital version, a studio that closed — rather than
opinion about the game's quality. CI checks the release year is plausible, that
`cover_url` is https, and that the notes are long enough to say something.

Without a `cover_url`, the page draws the title on a CRT instead of showing an
empty frame, so leaving it out is fine. You do not normally need to hunt for
the factual fields by hand:

```bash
go run ./cmd/enrich -catalog ./catalog
```

fills every missing `developer`, `publisher`, `year`, `genre`, `cover_url`,
`about` and `about_url` from the game's English Wikipedia article and its
Wikidata item. It adds only the missing lines, leaves everything a contributor
wrote untouched, never writes `trivia` or `why`, and lists the entries it could
not match so you can fill those in manually. It needs no credentials. When the
automatic match lands on the wrong game in a series, pin the article:
`go run ./cmd/enrich -set dark-cloud-2-ps2="Dark Chronicle"`.

`about` is the lead of the Wikipedia article and is shown with a link back to
it, which satisfies the CC BY-SA attribution Wikipedia text requires.

## Print variants

Track a variant separately when it prices differently — a PS2 black label
against its Greatest Hits reprint, or a GameCube original against Player's
Choice. Give each its own `id`, set `variant`, and exclude the other in
`negative` so the two do not contaminate each other.

## Barcodes

The codes printed on the back of the game's boxes, which let a phone pointed
at a box land on its entry, are not in this directory. **They live only in
the database** (Supabase, `library_codes`, readable by the service role
alone): no file in this repository or on the site lists them, a catalog file
with a `barcodes` list fails CI, and the tools that handle them never print
one. Each code is kept in its 13-digit form with the entry it names, the
edition printed on that box when it is a reprint (`greatest-hits`,
`players-choice`, `platinum`), so a Greatest Hits box scans to the base game
and the copy remembers which print it is, and who said so. Barcodes never
affect prices: nothing is priced by a code.

`go run ./cmd/barcodes` finds the catalog's codes in eBay's catalog and
stores them there, as the catalog's (`SUPABASE_URL` and
`SUPABASE_SERVICE_ROLE_KEY` set to the service role): for each entry with no
code yet it runs the entry's own search, counts the eBay products the
listings the classifier keeps are attached to, and reads the codes off each
product that at least three listings agree on. Reprints an entry keeps out of
its prices get a search of their own. Only codes printed for the entry's
region are kept: eBay's product for a US game sometimes carries only the
European box's code, and some old products carry a filler code (one half
printed twice) that is on no box. A code belongs to one entry: one two
entries both find is left out and reported. The searches use the
collector's daily quota, so by default a run leaves a catalog's worth of
calls for every scheduled collector run that has not finished since the
quota last reset. GitHub starts those runs hours late, so the tool asks the
repository's Actions history which have run rather than trusting the clock,
and counts both as still to come when it cannot read it. It resumes from
`.cache/barcodes.json` (a local file, never committed) the next day.
`-platforms`, `-only`, `-limit` and `-dry-run` narrow a run; `-v` prints
what each entry got and what was turned down, with every code hidden.

A harvest only ever adds codes, `-force` included, and a code an entry had
keeps the box details stored with it. When the rules improve,
`go run ./cmd/barcodes -rejudge` re-checks every stored code against the
products the cache remembers, with no API calls, and removes the ones that no
longer hold.

Codes people pair by hand in the scanner (a box eBay did not know) wait in
Supabase until `go run ./cmd/barcodes -reports` reviews them. A pairing is
stored, as a report's, when eBay's listings for that code are this game, or,
for a code eBay US has never listed, when two different people agree.
Everything else is printed for a person to look at.

## Shelf-only games

The catalog is curated: a game is on the boards because its market is worth
watching. A shelf holds more than that, and a copy of a game nobody collects
for the price still needs a name, a barcode and a value. `shelf_only: true`
adds such a game without putting it on the boards:

```yaml
  - id: uncharted-2-among-thieves-ps3
    title: "Uncharted 2: Among Thieves"
    shelf_only: true
    ebay:
      query: "Uncharted 2 Among Thieves (ps3, \"playstation 3\")"
      negative: ["greatest hits", "game of the year"]
```

A shelf-only game is in `catalog.json`, search and the scanner like any
other, and its price is in `prices.json` and on its platform's table. It is
priced once a week (`ShelfOnlyEveryDays` in `internal/pipeline`) and the runs
in between carry that price over without a call, so a few hundred of them
cost the quota about as much as a dozen board games. It never ranks on a
trending board. The query follows the same rules as any entry, and a game
that turns out to have a market worth watching drops the flag and joins the
boards on the next run.

## Games found by scanning

Codes people scan that nothing knows yet are looked up by `cmd/scans`, and
every answer is kept in the database: a box of a curated game becomes that
entry's code, a game the catalog lacks gets a code of its own (both as a
scan's), and a code eBay cannot place is remembered as a miss and asked
about again after 30 days. The games eBay found that the catalog lacks are
also written to `data/scanned.json`, without their codes, and join the
catalog the site serves as shelf-only entries priced weekly by their title
and console. The scheduled job writes and commits that file; this directory
stays the part a person reviews. The curated catalog always wins: a game
added here by hand replaces the scanned one on the next run, so promoting a
scanned game is a matter of writing its entry in the platform file.

## The game library

The catalog is curated; the scanner should still recognise a box of any game.
The game library names every retail release the public sources know, in every
region, with the barcodes printed on each box. It identifies games and prices
none. A library game is priced only once someone keeps or saves it on a
shelf: it then joins the catalog the site serves as a shelf-only entry,
priced weekly by its title and console. A catalog entry is still the only way
onto the boards.

**Barcodes live only in the database.** The library is kept in Supabase
(`supabase/migrations/0009_library.sql`), in tables nobody but the service
role can read. No file in this repository or on the site lists its codes,
and the tools that handle them print counts, never a code. The scanner asks
for one code at a time, signed in (`lookup_barcode`, at most 3000 a day per
person); pairing a box by hand searches games by title (`search_games`), and
a shelf names a library game by its id (`games_by_ids`). Neither returns a
code.

It is built, never edited by hand:

```bash
go run ./cmd/library -records ~/.iclaude/retroheat-library/records          # build and report
SUPABASE_URL=… SUPABASE_SERVICE_ROLE_KEY=… go run ./cmd/library -push      # store it
```

It reads the crawled release records (one JSONL file per source and
platform, kept outside the repository), this catalog, the scan job's games
and, from the database, the codes it already holds for them, and with `-push`
writes every game to `library_games` and every code the sources print to
`library_codes`, each with the game it names, the region and serial printed
on that box, and the source it came from. A code is labelled by who said so:
`catalog` (stored by `cmd/barcodes`), `scan` (a box eBay placed), `report` (a
person's pairing, checked), or its source. The first three are the
database's own: they match the records to this catalog's entries and are
never pushed or taken by the library.

How records become games:

- A game is one title on one platform. Records whose titles agree once case,
  accents, punctuation, a leading "The" and an edition or reprint label
  ("- Greatest Hits", "- Collector's Edition", "- Konami the Best") are set
  aside are one game, every region together. Its region is the first of
  NTSC-U, PAL and NTSC-J it has a release in, or none for a game released
  only elsewhere (Korea, Brazil).
- A game this catalog tracks takes the entry's id, found by a barcode the
  two share, then by title. Only a base entry matches by title: a black-label
  entry counts as one, a Greatest Hits, Player's Choice or Platinum entry
  never does. Any other game gets an id by the same rule as an entry. Shelves
  hold these ids, so a library game is never deleted.
- Records of one box (a shared code, or the same serial in the same region)
  are one release. The discs of a multi-disc game share a code and become one
  release, named by the first disc's serial.
- Every code belongs to one game. A code this catalog lists stays with its
  entry, and a code two library games claim is dropped from both: a scan
  naming the wrong game is worse than one naming none.
- Demos, betas, prototypes, kiosk discs, bundles and applications are left
  out. A platform the catalog does not have yet waits until it does.

The run prints, per platform, the games, releases and codes, the games with
at least one code, the games matched to this catalog and the codes dropped.
`-compare` is the accuracy check: it rebuilds the library without the codes
the database holds for the catalog, so a code reaches an entry only through
its title, and counts how many land on the same game. Both `-compare` and
`-push` need the database; without it the library is matched by titles
alone.

### Sources and credit

| Source | Gives | Terms |
| --- | --- | --- |
| [Redump](http://redump.org/) disc pages | Titles, serials and barcodes of PS2, PS3 and GameCube discs | No reuse terms published |
| [VGCollect](https://vgcollect.com/) item pages | Barcodes and item numbers, every platform | No terms page published |
| [Media Arts Database](https://mediaarts-db.artmuseums.go.jp/) ([dataset](https://github.com/mediaarts-db/dataset)), Agency for Cultural Affairs, Japan | JAN codes and product ids of Japanese releases | Free secondary use, credited, with edits noted |
| No-Intro and Redump DATs | Titles and regions, no codes | Title lists |

## Annotations

`annotations.yaml` holds the curated "why is this moving" notes shown on the
boards. This is the most valuable thing you can contribute, and it is the part
no competing price site publishes.

```yaml
- game_id: silent-hill-2-ps2
  date: 2024-10-08                # when the driver happened
  note: "The remake sent new players looking for the PS2 original."
  source_url: "https://example.com/article"
```

Keep the note to one plain sentence about a real driver — a remake or port
announcement, a store closure, a widely seen video, a discovery about print
runs. `game_id` must exist in a platform file and `date` must be `YYYY-MM-DD`;
both are checked in CI. The most recent annotation per game is the one shown.
