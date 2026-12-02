import { vi } from 'vitest'
import type { DetectedCode, ScanDeps } from '@/lib/scanner'

/**
 * For tests: a camera that shows whatever barcode the test holds up, read by
 * a detector that always agrees. Set view.code to put a box in the frame,
 * and back to null to take it away.
 */
export function fakeScanner(opts: { camera?: 'ok' | 'refused' } = {}) {
  const view = { code: null as string | null }
  const track = { stop: vi.fn(), getCapabilities: () => ({}) }
  const stream = { getTracks: () => [track], getVideoTracks: () => [track] } as unknown as MediaStream
  const deps: ScanDeps = {
    openCamera: vi.fn(async () => {
      if (opts.camera === 'refused') throw new DOMException('Permission denied', 'NotAllowedError')
      return stream
    }),
    loadDetector: async () => ({
      detect: async (): Promise<DetectedCode[]> =>
        view.code ? [{ rawValue: view.code, format: view.code.length === 12 ? 'upc_a' : 'ean_13' }] : [],
    }),
    imageOf: async () => ({}) as ImageBitmapSource,
    interval: 5,
    pairsTimeout: 3000,
  }
  return { view, track, deps }
}
