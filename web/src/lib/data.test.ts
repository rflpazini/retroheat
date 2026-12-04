import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { loadOptional, resetCache } from './data'

describe('a file that may not be there yet', () => {
  let calls: string[]
  beforeEach(() => {
    resetCache()
    calls = []
  })
  afterEach(() => vi.unstubAllGlobals())

  function serve(answer: (rel: string) => Response | Promise<Response>) {
    vi.stubGlobal('fetch', async (input: RequestInfo | URL) => {
      const url = String(input)
      const rel = url.slice(url.indexOf('/data/') + '/data/'.length)
      calls.push(rel)
      return answer(rel)
    })
  }

  it('reads a file once and answers repeats from memory', async () => {
    serve(() => new Response('{"as_of":"x"}', { status: 200 }))
    expect(await loadOptional('barcodes.json')).toEqual({ as_of: 'x' })
    expect(await loadOptional('barcodes.json')).toEqual({ as_of: 'x' })
    expect(calls).toEqual(['barcodes.json'])
  })

  it('takes a 404 as no file, remembers that, and joins asks made at the same moment', async () => {
    serve(() => new Response('{}', { status: 404 }))
    const [a, b] = await Promise.all([loadOptional('barcodes.json'), loadOptional('barcodes.json')])
    expect(a).toBeNull()
    expect(b).toBeNull()
    expect(await loadOptional('barcodes.json')).toBeNull()
    expect(calls).toEqual(['barcodes.json'])
  })

  it('fails on a network error and asks again next time, since a signal may come back', async () => {
    let up = false
    serve(() => {
      if (!up) throw new TypeError('Failed to fetch')
      return new Response('{"ok":true}', { status: 200 })
    })
    await expect(loadOptional('barcodes.json')).rejects.toThrow('Failed to fetch')
    up = true
    expect(await loadOptional('barcodes.json')).toEqual({ ok: true })
    expect(calls).toHaveLength(2)
  })

  it('fails on a server error rather than reading it as a missing file', async () => {
    serve(() => new Response('', { status: 503 }))
    await expect(loadOptional('barcodes.json')).rejects.toThrow('503')
  })

  it('forgets a missing file when the cache is reset', async () => {
    serve(() => new Response('{}', { status: 404 }))
    await loadOptional('barcodes.json')
    resetCache()
    await loadOptional('barcodes.json')
    expect(calls).toEqual(['barcodes.json', 'barcodes.json'])
  })
})
