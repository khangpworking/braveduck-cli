import { afterEach, expect, test, vi } from 'vitest'
import { gatherer, liveLink } from './live'

afterEach(() => vi.useRealTimers())

test('a burst of changes is one refetch', () => {
  vi.useFakeTimers()
  const refresh = vi.fn()
  const g = gatherer(refresh, () => false, 300)
  for (let i = 0; i < 20; i++) g.changed()
  vi.advanceTimersByTime(299)
  expect(refresh).not.toHaveBeenCalled()
  vi.advanceTimersByTime(1)
  expect(refresh).toHaveBeenCalledTimes(1)
  g.changed()
  vi.advanceTimersByTime(300)
  expect(refresh).toHaveBeenCalledTimes(2)
})

test('a hidden tab waits until it is looked at, then refetches once', () => {
  vi.useFakeTimers()
  const refresh = vi.fn()
  let hidden = true
  const g = gatherer(refresh, () => hidden, 300)
  g.changed()
  vi.advanceTimersByTime(300)
  g.changed()
  vi.advanceTimersByTime(300)
  expect(refresh).not.toHaveBeenCalled()
  g.shown() // still hidden: nothing
  expect(refresh).not.toHaveBeenCalled()
  hidden = false
  g.shown()
  g.shown()
  expect(refresh).toHaveBeenCalledTimes(1)
})

test('shown with nothing missed does nothing', () => {
  const refresh = vi.fn()
  gatherer(refresh, () => false).shown()
  expect(refresh).not.toHaveBeenCalled()
})

/** A stand-in for EventSource the test drives by hand. */
class FakeStream {
  readyState = 0
  onopen: (() => void) | null = null
  onerror: (() => void) | null = null
  closed = false
  listeners: Record<string, () => void> = {}
  addEventListener(name: string, f: () => void) {
    this.listeners[name] = f
  }
  close() {
    this.closed = true
    this.readyState = 2
  }
  open() {
    this.readyState = 1
    this.onopen?.()
  }
  fail() {
    this.readyState = 2
    this.onerror?.()
  }
}

function harness(status: () => Promise<number>) {
  const streams: FakeStream[] = []
  const changed = vi.fn()
  const unauthorized = vi.fn()
  const link = liveLink({
    connect: () => {
      const s = new FakeStream()
      streams.push(s)
      return s
    },
    probe: status,
    changed,
    unauthorized,
  })
  return { streams, changed, unauthorized, link }
}

test('a reconnected stream catches up on what it missed', () => {
  const h = harness(() => Promise.resolve(200))
  h.streams[0].open()
  expect(h.changed).not.toHaveBeenCalled()
  h.streams[0].readyState = 0 // the browser reconnects by itself
  h.streams[0].open()
  expect(h.changed).toHaveBeenCalledTimes(1)
  expect(h.link.state()).toBe('streaming')
})

test('polling goes back to the stream once it works again', async () => {
  vi.useFakeTimers()
  const h = harness(() => Promise.resolve(200))
  h.streams[0].open()
  h.streams[0].fail()
  await vi.advanceTimersByTimeAsync(0)
  expect(h.link.state()).toBe('polling')
  await vi.advanceTimersByTimeAsync(30_000)
  expect(h.changed).toHaveBeenCalledTimes(1) // the poll refetched
  expect(h.streams.length).toBe(2) // and tried the stream again
  h.streams[1].open()
  expect(h.link.state()).toBe('streaming')
  const n = h.changed.mock.calls.length
  await vi.advanceTimersByTimeAsync(90_000)
  expect(h.changed.mock.calls.length).toBe(n) // no more polling
  h.link.stop()
})

test('a dead token stops for good; a down server retries', async () => {
  vi.useFakeTimers()
  const dead = harness(() => Promise.resolve(401))
  dead.streams[0].fail()
  await vi.advanceTimersByTimeAsync(0)
  expect(dead.unauthorized).toHaveBeenCalledTimes(1)
  expect(dead.link.state()).toBe('dead')

  const down = harness(() => Promise.reject(new Error('offline')))
  down.streams[0].fail()
  await vi.advanceTimersByTimeAsync(3_000)
  expect(down.link.state()).toBe('retrying')
  expect(down.streams.length).toBe(2)
  down.link.stop()
})
