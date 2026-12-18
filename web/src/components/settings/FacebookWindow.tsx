// The Facebook groups you follow: whether each one can be read, a switch to
// stop taking its posts for a while without unfollowing, and Unfollow.
// Follow one by pasting its link in Add job.
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { Q, S, type FBGroup } from '@/lib/settings'
import { N_ } from '@/lib/n'
import { locale } from '@/lib/i18n'
import { Button } from '@/components/ui/button'
import { Switch } from '@/components/ui/switch'
import { cn } from '@/lib/utils'
import { Body, CloseButton, Footer, Loading, Problem, Win, useErr, useFresh, type WinProps } from './parts'

type MuseStatus = NonNullable<FBGroup['muse']>

const MUSE_STATE: Record<MuseStatus['state'], [string, string]> = {
  never_reported: [N_('Muse scan: not reported yet'), 'text-muted-foreground'],
  history_unknown: [N_('Muse scan: previous report details unavailable'), 'text-muted-foreground'],
  disabled: [N_('Muse scan: off'), 'text-muted-foreground'],
  paused: [N_('Muse scan: paused'), 'text-muted-foreground'],
  pending: [N_('Muse scan: delivery still arriving'), 'text-warning'],
  overdue: [N_('Muse scan: report overdue'), 'text-danger'],
  incomplete: [N_('Muse scan: last scan incomplete'), 'text-warning'],
  completed_no_recruitment: [N_('Muse scan: completed — no recruitment posts'), 'text-success'],
  all_seen: [N_('Muse scan: completed — all recruitment posts already seen'), 'text-success'],
  all_filtered: [N_('Muse scan: completed — everything submitted was filtered'), 'text-success'],
  all_duplicate: [N_('Muse scan: completed — everything submitted was already on your board'), 'text-success'],
  imported: [N_('Muse scan: completed'), 'text-success'],
  completed: [N_('Muse scan: completed'), 'text-success'],
}

// Safe failure categories from the server, localized here; raw client
// error text is never stored or shown. Unknown codes fall back generically.
const MUSE_FAILURE: Record<string, string> = {
  rate_limited: N_('rate limited'),
  access_lost: N_('access lost'),
  paging_incomplete: N_('paging incomplete'),
  network_error: N_('network error'),
  coverage_gap: N_('coverage gap — a full scan is required'),
  incremental_disabled: N_('incremental scanning is off — a full scan is required'),
  filter_changed: N_('filters changed during the scan — a full scan is required'),
  unknown: N_('incomplete scan'),
}

const FILTER_REASONS = [
  ['no_search_match', N_('No matching search term')],
  ['positive_title', N_('Missing required title keyword')],
  ['negative_title', N_('Excluded title keyword')],
  ['negative_content', N_('Excluded content keyword')],
  ['negative_company', N_('Excluded company')],
] as const

function FilterBreakdown({ m }: { m: MuseStatus }) {
  const { t } = useTranslation()
  if (!m.filtered) return null
  const counts: { label: string; count: number }[] = FILTER_REASONS.map(([key, label]) => ({
    label,
    count: m.filter_reasons?.[key] ?? 0,
  })).filter(row => row.count > 0)
  // Older reports and scans spanning an upgrade can lack some reasons.
  const missing = m.filtered - counts.reduce((total, row) => total + row.count, 0)
  if (missing > 0) counts.push({ label: N_('Reason unavailable'), count: missing })
  return (
    <span className="mt-1 block border-l-2 pl-2" data-muse-filter-reasons="">
      <span className="block font-medium">{t('Why posts were filtered')}</span>
      {counts.map(({ label, count }) => (
        <span key={label} className="flex justify-between gap-2 text-muted-foreground">
          <span>{t(label)}</span>
          <span className="shrink-0 tabular-nums">{count}</span>
        </span>
      ))}
    </span>
  )
}

const when = (iso?: string) =>
  iso ? new Date(iso).toLocaleString(locale(), { day: 'numeric', month: 'numeric', hour: '2-digit', minute: '2-digit' }) : ''

/** What the last Muse scan of this group did; owner boards only. */
function MuseScanStatus({ m }: { m: MuseStatus }) {
  const { t } = useTranslation()
  const [label, tone] = MUSE_STATE[m.state]
  return (
    <span className="block text-small" data-muse-state={m.state}>
      <span className={tone}>{t(label)}</span>
      {m.state === 'pending' || (m.state === 'overdue' && m.pending_total) ? (
        <span className="text-muted-foreground">
          {' '}
          {t('({received}/{total} parts received)', { received: m.pending_received ?? 0, total: m.pending_total ?? 0 })}
        </span>
      ) : null}
      <span className="block text-muted-foreground">
        {m.last_success_at
          ? t('Last successful scan: {time}.', { time: when(m.last_success_at) })
          : m.state === 'history_unknown'
            ? t('Previous scan details are unavailable.')
            : t('No successful scan yet.')}
        {m.next_due_at ? ' ' + t('Next due: {time}.', { time: when(m.next_due_at) }) : ''}
        {m.new_jobs !== undefined
          ? ' ' +
            (m.new_jobs === 1
              ? t('1 new job from the last scan.')
              : t('{n} new jobs from the last scan.', { n: m.new_jobs }))
          : ''}
      </span>
      {m.discovered !== undefined ? (
        <span className="block text-muted-foreground">
          {t('Found {discovered} → recruitment {recruitment} → already seen {seen} → submitted {submitted} → imported {imported} / duplicate {duplicate} / filtered {filtered}', {
            discovered: m.discovered,
            recruitment: m.recruitment ?? 0,
            seen: m.already_seen ?? 0,
            submitted: m.submitted ?? 0,
            imported: m.imported ?? 0,
            duplicate: m.duplicate ?? 0,
            filtered: m.filtered ?? 0,
          })}
          {m.mode === 'incremental' ? ' ' + t('(incremental counts cover the scanned range from {time})', { time: when(m.scan_from) }) : ''}
        </span>
      ) : m.last_attempt_at ? (
        <span className="block text-muted-foreground">{t('Scan counts are unavailable for earlier reports.')}</span>
      ) : null}
      <FilterBreakdown m={m} />
      {m.failure_category ? (
        <span className="block text-warning">
          {m.consecutive_failures > 0
            ? t('Failure: {reason} ({n} in a row)', {
                reason: t(MUSE_FAILURE[m.failure_category] ?? 'incomplete scan'),
                n: m.consecutive_failures,
              })
            : t('Failure: {reason}', { reason: t(MUSE_FAILURE[m.failure_category] ?? 'incomplete scan') })}
        </span>
      ) : null}
    </span>
  )
}

const VISIBILITY: Record<FBGroup['visibility'], [string, string]> = {
  checking: [N_("Checking whether it's public…"), 'text-muted-foreground'],
  public: [N_('Public — its job posts come to your board'), 'text-success'],
  private: [N_('Private — only members see its posts. Paste the posts you want (link + text).'), 'text-warning'],
  unavailable: [N_("Can't be read right now"), 'text-danger'],
}

/** Only http(s) links are links; anything else isn't clickable. */
const safeUrl = (u: string) => (/^https?:\/\//i.test(u) ? u : undefined)

export function FacebookWindow(p: WinProps) {
  const { t } = useTranslation()
  return (
    <Win {...p} title={t('Facebook groups you follow')} intro={t('To follow a group, paste its link in Add job.')}>
      <FacebookBody />
      <Footer>
        <CloseButton />
      </Footer>
    </Win>
  )
}

function FacebookBody() {
  const { t } = useTranslation()
  const err = useErr()
  const qc = useQueryClient()
  const q = useFresh(Q.fbGroups, S.fbGroups)
  const unfollow = useMutation({
    mutationFn: S.unfollow,
    onSuccess: () => void qc.invalidateQueries({ queryKey: Q.fbGroups }),
    onError: e => toast.error(err(e)),
  })
  const pause = useMutation({
    mutationFn: ({ g, paused }: { g: FBGroup; paused: boolean }) => S.pauseGroup(g.key, paused),
    onMutate: ({ g, paused }) => {
      const before = qc.getQueryData<FBGroup[]>(Q.fbGroups)
      qc.setQueryData<FBGroup[]>(Q.fbGroups, l => l?.map(x => (x.key === g.key ? { ...x, paused } : x)))
      return before
    },
    onError: (e, _, before) => {
      qc.setQueryData(Q.fbGroups, before)
      toast.error(err(e))
    },
    onSettled: () => void qc.invalidateQueries({ queryKey: Q.fbGroups }),
  })
  if (q.isError) return <Body><Problem>{err(q.error)}</Problem></Body>
  if (!q.ready) return <Body><Loading /></Body>
  if (!q.data.length) return <Body><p className="text-muted-foreground">{t("You don't follow any Facebook groups yet.")}</p></Body>
  return (
    <Body>
      <ul>
        {q.data.map(g => {
          const [label, tone] = VISIBILITY[g.visibility] ?? [g.visibility, 'text-muted-foreground']
          return (
            <li key={g.key} className="flex items-center justify-between gap-3 border-b py-3 last:border-b-0" data-group={g.key}>
              <Switch
                checked={!g.paused}
                onCheckedChange={on => pause.mutate({ g, paused: !on })}
                aria-label={t('{group}: take its job posts', { group: g.name || g.url })}
              />
              <span className="min-w-0 flex-1 wrap-anywhere">
                <a href={safeUrl(g.url)} target="_blank" rel="noopener noreferrer" className="font-semibold underline-offset-4 hover:underline">
                  {g.name || g.url}
                </a>
                {g.paused ? (
                  <span className="block text-small text-muted-foreground">{t('Off — its posts don’t come to your board')}</span>
                ) : (
                  <span className={cn('block text-small', tone)}>
                    {t(label)}
                    {g.note ? ` — ${g.note}` : ''}
                  </span>
                )}
                {g.muse ? <MuseScanStatus m={g.muse} /> : null}
              </span>
              <Button variant="outline" className="h-11 shrink-0" disabled={unfollow.isPending} onClick={() => unfollow.mutate(g.key)}>
                {t('Unfollow')}
              </Button>
            </li>
          )
        })}
      </ul>
    </Body>
  )
}
