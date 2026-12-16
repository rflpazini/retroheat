import type { HuntListing } from '../lib/hunt'

/** A listing with every column filled the way the collector would; override what the test is about. */
export function listing(over: Partial<HuntListing> & { id: string }): HuntListing {
  return {
    source: 'olx',
    url: `https://sp.olx.com.br/${over.id}`,
    title: 'Test Kart 64',
    price_cents: 15000,
    state: 'SP',
    city: 'Campinas',
    posted_at: null,
    first_seen_at: '2026-12-16T12:00:00Z',
    last_seen_at: '2026-12-16T12:00:00Z',
    platform: 'n64',
    kind: 'game',
    authenticity: 'unknown',
    game_ids: [],
    ref_cents: null,
    discount_pct: null,
    reasons: [],
    thumb_url: null,
    active: true,
    ...over,
  }
}
