// "Go through them": one job per screen, three answers, the next job comes
// by itself. For working through a long list of new jobs without losing the
// thread: no windows open on top, the keys do it all.
import { useEffect, useReducer, useRef, useState } from 'react'
import { ArrowUpRight, Check, ChevronRight, PartyPopper } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { useQuery } from '@tanstack/react-query'
import { getJob, type Job, type Status } from '@/lib/api'
import { GRADES, grade, postingUrl, reasons } from '@/lib/jobs'
import { N_ } from '@/lib/n'
import { noReview, review, reviewKey, reviewStep, type Tally } from '@/lib/board'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Progress } from '@/components/ui/progress'
import { Due, GradeBadge, PayKm, Warning } from './bits'

type ReviewTab = 'assessment' | 'summary' | 'original'
const TABS: { id: ReviewTab; label: string }[] = [
  { id: 'assessment', label: N_('Assessment') },
  { id: 'summary', label: N_('JD summary') },
  { id: 'original', label: N_('Original JD') },
]

/**
 * The saved summary: AI bullets when there are any, else the posting's
 * own summary, else a labeled excerpt of the full text. Never generated
 * here — reading only.
 */
function JDSummary({ job, detail }: { job: Job; detail: Job | undefined }) {
  const { t } = useTranslation()
  const points = (detail?.jd_ai_summary ?? '')
    .split('\n')
    .map(x => x.replace(/^\s*[-•*]\s*/, '').trim())
    .filter(Boolean)
  if (points.length) {
    return (
      <ul className="list-disc space-y-1 pl-5 text-body">
        {points.map(pt => (
          <li key={pt} className="break-words">{pt}</li>
        ))}
      </ul>
    )
  }
  const summary = detail?.jd_summary || job.jd_summary
  if (summary) return <p className="text-body whitespace-pre-line break-words">{summary}</p>
  // Fallback excerpt: caption and transcribed image text stay separate
  // sections, so machine-read words are labelled as such even when a
  // caption exists too. Failed/absent OCR simply has no second section.
  const caption = detail?.jd_full ?? ''
  const imageText = detail?.image_text ?? ''
  if (caption || imageText) {
    const excerpt = (s: string) => `${s.slice(0, 600)}${s.length > 600 ? '…' : ''}`
    return (
      <div className="space-y-3">
        <p className="text-sm font-medium text-muted-foreground">{t('Excerpt from the original posting')}</p>
        {caption && <p className="text-body whitespace-pre-wrap break-words">{excerpt(caption)}</p>}
        {imageText && (
          <div className="space-y-1">
            <p className="text-sm font-medium text-muted-foreground">{t('Text from images (machine-read)')}</p>
            <p className="text-body whitespace-pre-wrap break-words">{excerpt(imageText)}</p>
          </div>
        )}
      </div>
    )
  }
  return <p className="text-muted-foreground">{t('No description saved for this job.')}</p>
}

export function QuickReview({ jobs, open, onOpenChange, onMove }: {
  jobs: Job[]
  open: boolean
  onOpenChange: (o: boolean) => void
  onMove: (job: Job, to: Status) => Promise<unknown>
}) {
  const { t } = useTranslation()
  const [state, dispatch] = useReducer(review, noReview)
  // The list is taken when it opens, so jobs don't move under the reader.
  useEffect(() => {
    if (open) dispatch({ type: 'start', jobs })
  }, [open]) // eslint-disable-line react-hooks/exhaustive-deps

  const [tab, setTab] = useState<ReviewTab>('assessment')
  const panelRef = useRef<HTMLDivElement>(null)
  const bodyRef = useRef<HTMLDivElement>(null)
  const tabRefs = useRef<(HTMLButtonElement | null)[]>([])
  const titleRef = useRef<HTMLHeadingElement>(null)
  const { queue, i, tally, failed } = state
  const asking = reviewStep(state) === 'asking'
  const job = queue[i]
  // The JD text is not in the list copy; fetch this job's detail only
  // when a JD tab is open. Keyed by job id, so a previous job's text can
  // never show for the current one. No AI call: saved fields only.
  const detail = useQuery({
    queryKey: ['job', job?.id],
    queryFn: () => getJob(job!.id),
    enabled: open && !!job && tab !== 'assessment',
    retry: false,
  })
  // A new job (or tab) starts at the top; the chosen tab itself is kept.
  useEffect(() => {
    if (panelRef.current) panelRef.current.scrollTop = 0
    if (bodyRef.current) bodyRef.current.scrollTop = 0
  }, [job?.id, tab])
  const next = (what: keyof Tally) => dispatch({ type: 'answer', what })
  const later = () => job && next('later')
  // The next job comes at once; a move that then fails is taken back off
  // the tally and named on the end screen (its error toast shows too).
  const move = (to: Status, what: keyof Tally) => {
    if (!job) return
    const moved = job
    onMove(moved, to).catch(() => dispatch({ type: 'failed', job: moved, what }))
    next(what)
  }
  const skip = () => move('closed', 'skipped')
  const applied = () => move('applied', 'applied')
  const openPosting = () => {
    const url = job && postingUrl(job)
    if (url) window.open(url, '_blank', 'noopener')
    dispatch({ type: 'ask' })
  }

  useEffect(() => {
    if (!open) return
    const onKey = (e: KeyboardEvent) => {
      // Keys on the tablist or Retry belong to them, never to
      // open/advance shortcuts. Reading the panel keeps shortcuts.
      if ((e.target as HTMLElement | null)?.closest?.('[role="tablist"], [data-review-retry]')) return
      const act = reviewKey(e, asking)
      if (act === 'open') openPosting()
      else if (act === 'applied') applied()
      else if (act === 'skip') skip()
      else if (act === 'later') later()
      else return
      e.preventDefault()
    }
    addEventListener('keydown', onKey)
    return () => removeEventListener('keydown', onKey)
  })

  const total = queue.length
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        layout="panel"
        className="sm:max-w-2xl"
        aria-describedby={undefined}
        onOpenAutoFocus={e => {
          // Land on the neutral heading, not a tab or action, so the
          // review keys (→ later, X, A) work from the first press.
          e.preventDefault()
          titleRef.current?.focus()
        }}
      >
        <DialogHeader bar>
          <DialogTitle ref={titleRef} tabIndex={-1}>{t('Go through your jobs')}</DialogTitle>
          {job && <DialogDescription>{t('{n} of {total}', { n: i + 1, total })}</DialogDescription>}
        </DialogHeader>
        <div className="shrink-0 px-5 pt-3">
          <Progress value={total ? (Math.min(i, total) / total) * 100 : 0} aria-label={t('{n} of {total}', { n: Math.min(i + 1, total), total })} />
        </div>
        {job ? (
          <>
          <div ref={bodyRef} className="min-h-0 flex-1 space-y-4 overflow-y-auto px-5 py-4" data-review-job={job.id}>
            <div className="flex items-start gap-4">
              <GradeBadge job={job} size="lg" />
              <div className="min-w-0">
                <h3 className="text-2xl leading-tight font-semibold break-words">{job.title}</h3>
                <p className="text-muted-foreground break-words">{job.company}</p>
                <p className="text-body font-medium">
                  <PayKm job={job} />
                </p>
                <span className="flex flex-wrap gap-x-3">
                  <Due job={job} />
                  <Warning job={job} all />
                </span>
              </div>
            </div>
            <div data-review-tabs>
              <div role="tablist" aria-label={t('Job description')} className="flex gap-1 rounded-xl bg-muted/60 p-1">
                {TABS.map((tb, ti) => (
                  <button
                    key={tb.id}
                    ref={el => { tabRefs.current[ti] = el }}
                    type="button"
                    role="tab"
                    id={`review-tab-${tb.id}`}
                    aria-selected={tab === tb.id}
                    aria-controls={`review-panel-${tb.id}`}
                    tabIndex={tab === tb.id ? 0 : -1}
                    className={`min-h-11 flex-1 rounded-lg px-2 text-sm font-medium ${tab === tb.id ? 'bg-background shadow-sm' : 'text-muted-foreground'}`}
                    onClick={() => setTab(tb.id)}
                    onKeyDown={e => {
                      const last = TABS.length - 1
                      const to = e.key === 'ArrowRight' ? (ti + 1) % TABS.length
                        : e.key === 'ArrowLeft' ? (ti + last) % TABS.length
                        : e.key === 'Home' ? 0
                        : e.key === 'End' ? last
                        : null
                      if (to === null) return
                      e.preventDefault()
                      e.stopPropagation()
                      setTab(TABS[to].id)
                      tabRefs.current[to]?.focus()
                    }}
                  >
                    {t(tb.label)}
                  </button>
                ))}
              </div>
              <div
                ref={panelRef}
                role="tabpanel"
                id={`review-panel-${tab}`}
                aria-labelledby={`review-tab-${tab}`}
                tabIndex={0}
                className="mt-2 rounded-xl bg-muted/60 p-4 break-words"
              >
                {tab === 'assessment' ? (
                  grade(job) !== '?' ? (
                    <ul className="space-y-1.5">
                      <li className="font-semibold">{t(GRADES[grade(job)].label)}</li>
                      {reasons(job).slice(0, 3).map(r => (
                        <li key={r} className="flex items-start gap-2 break-words">
                          <ChevronRight className="mt-1 size-4 shrink-0 text-muted-foreground" />
                          {r}
                        </li>
                      ))}
                    </ul>
                  ) : (
                    <p className="text-muted-foreground">{t('No assessment yet.')}</p>
                  )
                ) : detail.isPending ? (
                  <p className="text-muted-foreground" role="status">{t('Loading…')}</p>
                ) : detail.isError ? (
                  <div className="space-y-2">
                    <p className="text-danger" role="alert">{t("Couldn't load the job description.")}</p>
                    <Button variant="outline" className="h-11" data-review-retry onClick={() => void detail.refetch()}>
                      {t('Try again')}
                    </Button>
                  </div>
                ) : tab === 'summary' ? (
                  <JDSummary job={job} detail={detail.data} />
                ) : detail.data?.jd_full || detail.data?.image_text ? (
                  <div className="space-y-3">
                    {detail.data.jd_full && (
                      <p className="text-body whitespace-pre-wrap break-words">{detail.data.jd_full}</p>
                    )}
                    {detail.data.image_text && (
                      <div className="space-y-1">
                        <p className="text-sm font-medium text-muted-foreground">{t('Text from images (machine-read)')}</p>
                        <p className="text-body whitespace-pre-wrap break-words">{detail.data.image_text}</p>
                      </div>
                    )}
                  </div>
                ) : (
                  <p className="text-muted-foreground">{t('No description saved for this job.')}</p>
                )}
              </div>
            </div>
          </div>
          <div className="shrink-0 space-y-2 border-t px-5 py-3">
            {asking ? (
              <div className="space-y-2 text-center">
                <p className="text-lg font-semibold">{t('Did you send your CV?')}</p>
                <div className="grid grid-cols-2 gap-2">
                  <Button size="xl" onClick={applied}>
                    <Check />
                    {t('Yes, I applied')} <kbd className="opacity-60">Y</kbd>
                  </Button>
                  <Button size="xl" variant="outline" onClick={later}>
                    {t('Not yet, next job')} <kbd className="opacity-60">→</kbd>
                  </Button>
                </div>
              </div>
            ) : (
              <div className="grid gap-2 sm:grid-cols-3">
                <Button size="xl" onClick={openPosting}>
                  {t('Open to apply')}
                  <ArrowUpRight />
                </Button>
                <Button size="xl" variant="outline" onClick={later}>
                  {t('Later')} <kbd className="opacity-60">→</kbd>
                </Button>
                <Button size="xl" variant="outline" onClick={skip}>
                  {t('Not a fit')} <kbd className="opacity-60">X</kbd>
                </Button>
              </div>
            )}
            <p className="text-center text-sm text-muted-foreground">{t('Keys: Enter open · A applied · → later · X not a fit · Esc stop')}</p>
          </div>
          </>
        ) : (
          <div className="min-h-0 flex-1 space-y-4 overflow-y-auto px-5 py-6 text-center" data-review-done>
            <PartyPopper className="mx-auto size-12 text-warning" />
            <p className="text-2xl font-semibold">{t('All done!')}</p>
            <p className="text-body text-muted-foreground">
              {t('You went through {n} jobs: applied to {a}, skipped {s}, kept {l} for later.', {
                n: total,
                a: tally.applied,
                s: tally.skipped,
                l: tally.later,
              })}
            </p>
            {failed.length > 0 && (
              <p className="text-body text-danger" role="alert" data-review-failed>
                {t("These didn't save and stay where they were: {jobs}", { jobs: failed.map(j => j.title).join(', ') })}
              </p>
            )}
            <Button size="lg" onClick={() => onOpenChange(false)}>
              {t('Back to the list')}
            </Button>
          </div>
        )}
      </DialogContent>
    </Dialog>
  )
}
