// "Go through them": one job per screen, three answers, the next job comes
// by itself. For working through a long list of new jobs without losing the
// thread: no windows open on top, the keys do it all.
import { useEffect, useReducer } from 'react'
import { ArrowUpRight, Check, ChevronRight, PartyPopper, X } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import type { Job, Status } from '@/lib/api'
import { GRADES, grade, postingUrl, reasons } from '@/lib/jobs'
import { noReview, review, reviewKey, reviewStep, type Tally } from '@/lib/board'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Progress } from '@/components/ui/progress'
import { Due, GradeBadge, PayKm, Warning } from './bits'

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

  const { queue, i, tally, failed } = state
  const asking = reviewStep(state) === 'asking'
  const job = queue[i]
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
      <DialogContent className="sm:max-w-2xl" aria-describedby={undefined}>
        <DialogHeader>
          <DialogTitle>{t('Go through your jobs')}</DialogTitle>
          {job && <DialogDescription>{t('{n} of {total}', { n: i + 1, total })}</DialogDescription>}
        </DialogHeader>
        <Progress value={total ? (Math.min(i, total) / total) * 100 : 0} aria-label={t('{n} of {total}', { n: Math.min(i + 1, total), total })} />
        {job ? (
          <div className="space-y-4" data-review-job={job.id}>
            <div className="flex items-start gap-4">
              <GradeBadge job={job} size="lg" />
              <div className="min-w-0">
                <h3 className="text-2xl leading-tight font-semibold">{job.title}</h3>
                <p className="text-muted-foreground">{job.company}</p>
                <p className="text-body font-medium">
                  <PayKm job={job} />
                </p>
                <span className="flex flex-wrap gap-x-3">
                  <Due job={job} />
                  <Warning job={job} all />
                </span>
              </div>
            </div>
            {grade(job) !== '?' && (
              <ul className="space-y-1.5 rounded-xl bg-muted/60 p-4">
                <li className="font-semibold">{t(GRADES[grade(job)].label)}</li>
                {reasons(job).slice(0, 3).map(r => (
                  <li key={r} className="flex items-start gap-2">
                    <ChevronRight className="mt-1 size-4 shrink-0 text-muted-foreground" />
                    {r}
                  </li>
                ))}
              </ul>
            )}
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
                  <X />
                  {t('Not a fit')} <kbd className="opacity-60">X</kbd>
                </Button>
              </div>
            )}
            <p className="text-center text-sm text-muted-foreground">{t('Keys: Enter open · A applied · → later · X not a fit · Esc stop')}</p>
          </div>
        ) : (
          <div className="space-y-4 py-6 text-center" data-review-done>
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
