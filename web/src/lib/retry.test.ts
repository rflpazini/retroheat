import { describe, expect, it, vi } from 'vitest'
import { explainError, isClockSkew, retryOnClockSkew, retryWithoutColumns, skewMessage } from './retry'

describe('retrying a request the database refused for clock skew', () => {
  it('recognises PostgREST\'s "issued at future" refusal by code or by message', () => {
    expect(isClockSkew({ code: 'PGRST303', message: 'JWT issued at future' })).toBe(true)
    expect(isClockSkew({ message: 'JWT issued at future' })).toBe(true)
    expect(isClockSkew({ code: 'PGRST301', message: 'JWT expired' })).toBe(false)
    expect(isClockSkew(null)).toBe(false)
  })

  it('retries with a pause until the token is old enough, then returns the good result', async () => {
    vi.useFakeTimers()
    let calls = 0
    const run = vi.fn(async () => {
      calls++
      return calls < 3 ? { data: null, error: { code: 'PGRST303', message: 'JWT issued at future' } } : { data: 'ok', error: null }
    })
    const promise = retryOnClockSkew(run)
    await vi.runAllTimersAsync()
    expect(await promise).toEqual({ data: 'ok', error: null })
    expect(calls).toBe(3)
    vi.useRealTimers()
  })

  it('gives up after the retries and hands back the last error', async () => {
    vi.useFakeTimers()
    const run = vi.fn(async () => ({ data: null, error: { code: 'PGRST303', message: 'JWT issued at future' } }))
    const promise = retryOnClockSkew(run)
    await vi.runAllTimersAsync()
    const result = await promise
    expect(result.error?.code).toBe('PGRST303')
    expect(run).toHaveBeenCalledTimes(3)
    vi.useRealTimers()
  })

  it('does not retry other errors, or successes', async () => {
    const other = vi.fn(async () => ({ data: null, error: { code: '42501', message: 'permission denied' } }))
    expect((await retryOnClockSkew(other)).error?.code).toBe('42501')
    expect(other).toHaveBeenCalledTimes(1)
    const fine = vi.fn(async () => ({ data: 1, error: null }))
    expect((await retryOnClockSkew(fine)).data).toBe(1)
    expect(fine).toHaveBeenCalledTimes(1)
  })

  it('explains the refusal in plain words and keeps the original text', () => {
    expect(skewMessage({ code: 'PGRST303', message: 'JWT issued at future' })).toMatch(/clock/i)
    expect(skewMessage({ code: 'PGRST303', message: 'JWT issued at future' })).toContain('JWT issued at future')
    expect(skewMessage({ message: 'permission denied' })).toBe('permission denied')
  })
})

describe('explainError', () => {
  it('names a missing column as a migration not yet applied', () => {
    const text = explainError({ code: 'PGRST204', message: "Could not find the 'paid_cents' column of 'collection_items' in the schema cache" })
    expect(text).toMatch(/migration/i)
    expect(text).toContain('paid_cents')
  })

  it('otherwise defers to the clock-skew wording', () => {
    expect(explainError({ code: 'PGRST303', message: 'JWT issued at future' })).toMatch(/clock/i)
    expect(explainError({ message: 'permission denied' })).toBe('permission denied')
  })
})

describe('writing to a store that predates a migration', () => {
  const missing = { data: null, error: { code: 'PGRST204', message: "Could not find the 'barcode' column of 'collection_items' in the schema cache" } }

  it('writes again without the columns the store does not have yet, so the copy still lands', async () => {
    const run = vi.fn(async (rows: Record<string, unknown>[]) => ('barcode' in rows[0] ? missing : { data: rows, error: null }))
    const result = await retryWithoutColumns([{ game_id: 'okami-ps2', barcode: '0013388250089', edition: null }], ['edition', 'barcode'], run)
    expect(result.error).toBeNull()
    expect(run).toHaveBeenCalledTimes(2)
    expect(run.mock.calls[1][0]).toEqual([{ game_id: 'okami-ps2' }])
  })

  // The insert nests one retry per migration (supabase.ts): a store that
  // has 0006 but not 0007 keeps the edition and barcode and drops only the
  // region, and a store with neither still takes the copy.
  it('peels one migration at a time when two are missing', async () => {
    const lacks = (store: string[]) =>
      vi.fn(async (rows: Record<string, unknown>[]) => {
        const col = Object.keys(rows[0]).find((k) => !store.includes(k))
        if (!col) return { data: rows, error: null }
        return { data: null, error: { code: 'PGRST204', message: `Could not find the '${col}' column of 'collection_items' in the schema cache` } }
      })
    const row = { game_id: 'okami-ps2', condition: 'cib', barcode: '4976219001234', edition: null, region: 'NTSC-J', serial: 'SLPM-66374' }
    const insert = (run: ReturnType<typeof lacks>) =>
      retryWithoutColumns([row], ['region', 'serial'], (outer) => retryWithoutColumns(outer, ['edition', 'barcode'], run))

    const with0006 = lacks(['game_id', 'condition', 'barcode', 'edition'])
    const kept = await insert(with0006)
    expect(kept.error).toBeNull()
    expect(kept.data).toEqual([{ game_id: 'okami-ps2', condition: 'cib', barcode: '4976219001234', edition: null }])

    const neither = lacks(['game_id', 'condition'])
    const bare = await insert(neither)
    expect(bare.error).toBeNull()
    expect(bare.data).toEqual([{ game_id: 'okami-ps2', condition: 'cib' }])
  })

  it('does not retry for any other refusal, or for a column it was not told about', async () => {
    const denied = vi.fn(async () => ({ data: null, error: { message: 'permission denied' } }))
    expect((await retryWithoutColumns([{ barcode: 'x' }], ['barcode'], denied)).error?.message).toBe('permission denied')
    expect(denied).toHaveBeenCalledTimes(1)

    const paid = { data: null, error: { code: 'PGRST204', message: "Could not find the 'paid_cents' column of 'collection_items' in the schema cache" } }
    const other = vi.fn(async () => paid)
    expect((await retryWithoutColumns([{ barcode: 'x', paid_cents: 1 }], ['barcode'], other)).error).toBe(paid.error)
    expect(other).toHaveBeenCalledTimes(1)
  })
})
