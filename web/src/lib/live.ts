// Live updates: the server sends "changed" on /api/events whenever the
// database changes (any face: board, CLI, MCP, crawls), and the board
// refetches what it shows. EventSource reconnects by itself (and the board
// then refetches once, to catch up); when it gives up, one probe says why: a
// restarted server (401: the page's token is dead), a server that's down
// (try again in a few seconds), or one that can't watch its database
// (refetch every 30 s, trying the stream again each time). See liveLink.
//
// Changes come in bursts (a crawl adds twenty jobs, Jev rates them one by
// one), so they're gathered into one refetch a moment after the last; and a
// tab out of sight doesn't refetch at all until it's looked at again.
import type { QueryClient } from '@tanstack/react-query'
import { onUnauthorized, token } from './api'

/** How long a burst of changes is gathered before one refetch. */
export const GATHER_MS = 300

/**
 * Turns a stream of "something changed" into as few refetches as possible:
 * one per burst, none while hidden() says nobody's looking, one when they
 * look again if anything changed meanwhile.
 */
export function gatherer(refresh: () => void, hidden: () => boolean, wait = GATHER_MS) {
  let timer: ReturnType<typeof setTimeout> | undefined
  let missed = false
  const run = () => {
    timer = undefined
    if (hidden()) missed = true
    else refresh()
  }
  return {
    changed() {
      if (timer === undefined) timer = setTimeout(run, wait)
    },
    shown() {
      if (missed && !hidden()) {
        missed = false
        refresh()
      }
    },
    stop() {
      clearTimeout(timer)
    },
  }
}

/** The part of EventSource the link uses. */
export interface Stream {
  readyState: number
  onopen: ((ev: Event) => unknown) | null
  onerror: ((ev: Event) => unknown) | null
  addEventListener(name: 'changed', f: () => void): void
  close(): void
}

/**
 * Where the live link is:
 * - streaming: the stream is open;
 * - retrying: the server can't be reached, the stream is tried again in 3 s;
 * - polling: the server answers but the stream closed (it can't watch its
 *   database): refetch every 30 s and try the stream again each time;
 * - dead: the page's token was refused (the server restarted). Final.
 */
export type LiveState = 'connecting' | 'streaming' | 'retrying' | 'polling' | 'dead'

const CLOSED = 2 // EventSource.CLOSED
export const RETRY_MS = 3_000
export const POLL_MS = 30_000

export interface LiveDeps {
  connect: () => Stream
  /** The status of a cheap authorized request; rejects when the server can't be reached. */
  probe: () => Promise<number>
  changed: () => void
  unauthorized: () => void
}

/** The live link's state machine, with the stream and the probe passed in. */
export function liveLink({ connect, probe, changed, unauthorized }: LiveDeps) {
  let state: LiveState = 'connecting'
  let es: Stream | null = null
  let opened = false // a later open catches up on what was missed meanwhile
  let retry: ReturnType<typeof setTimeout> | undefined
  let poll: ReturnType<typeof setInterval> | undefined

  const stopPolling = () => {
    clearInterval(poll)
    poll = undefined
  }
  const open = () => {
    if (state === 'dead') return
    es?.close()
    const s = connect()
    es = s
    s.addEventListener('changed', changed)
    s.onopen = () => {
      if (opened) changed()
      opened = true
      state = 'streaming'
      stopPolling()
    }
    s.onerror = () => {
      if (s.readyState !== CLOSED || s !== es) return // the browser reconnects by itself
      probe().then(
        status => {
          if (status === 401) {
            state = 'dead'
            stopPolling()
            unauthorized()
            return
          }
          state = 'polling'
          poll ??= setInterval(() => {
            changed()
            open()
          }, POLL_MS)
        },
        () => {
          state = 'retrying'
          retry = setTimeout(open, RETRY_MS)
        },
      )
    }
  }
  open()
  return {
    state: () => state,
    stop() {
      es?.close()
      stopPolling()
      clearTimeout(retry)
    },
  }
}

export function startLive(qc: QueryClient) {
  // Refetch what's on screen; the rest is marked stale and refetches when shown.
  const g = gatherer(() => void qc.invalidateQueries(), () => document.hidden)
  const onShown = () => g.shown()
  document.addEventListener('visibilitychange', onShown)
  const link = liveLink({
    connect: () => new EventSource(`/api/events?token=${encodeURIComponent(token)}`),
    probe: () =>
      fetch('/api/jobs?view=list', { headers: { Authorization: `Bearer ${token}` }, cache: 'no-store' }).then(r => r.status),
    changed: () => g.changed(),
    unauthorized: onUnauthorized,
  })
  return () => {
    link.stop()
    g.stop()
    document.removeEventListener('visibilitychange', onShown)
  }
}
