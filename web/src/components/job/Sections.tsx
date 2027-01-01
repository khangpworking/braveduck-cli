// The folded parts of a job: notes, the CV and email for it, the posting
// itself, and what other AIs thought. Closed until wanted, so the job reads
// short.
import { lazy, Suspense, useEffect, useRef, useState } from 'react'
import { ChevronRight, Download, FilePen, Mail, Sparkles } from 'lucide-react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { ApiError, jobChanged, type Job } from '@/lib/api'
import { Q, S, hostedOf } from '@/lib/settings'
import { CVReady } from '@/lib/gen/jobs'
import { notesAutosave } from '@/lib/jobEdit'
import { disconnectGmail, download, draftOf, getGmailPreview, getGmailStatus, getRatingConfig, mailto, sendGmailPreview, type Draft, type GmailPreview } from '@/lib/jobApi'
import { locale } from '@/lib/i18n'
import { Button } from '@/components/ui/button'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import {
  AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription,
  AlertDialogFooter, AlertDialogHeader, AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import type { JobActions } from './useJobActions'

const CVEditor = lazy(() => import('@/components/cv/CVEditor').then(m => ({ default: m.CVEditor })))

export function Section({ title, hint, open, children }: {
  title: string
  hint?: string
  open?: boolean
  children: React.ReactNode
}) {
  return (
    <div className="border-t">
    <Collapsible defaultOpen={open}>
      <CollapsibleTrigger asChild>
        <button type="button" className="group flex min-h-14 w-full items-center gap-3 text-left">
          <span className="flex-1">
            <span className="block text-body font-semibold">{title}</span>
            {hint && <span className="block text-sm text-muted-foreground">{hint}</span>}
          </span>
          <ChevronRight className="size-5 text-muted-foreground transition-transform group-data-[state=open]:rotate-90" />
        </button>
      </CollapsibleTrigger>
      <CollapsibleContent>
        <div className="space-y-3 pb-4">{children}</div>
      </CollapsibleContent>
    </Collapsible>
    </div>
  )
}

/** Notes save themselves half a second after the last key (lib/jobEdit.ts). */
export function Notes({ job, a }: { job: Job; a: JobActions }) {
  const { t } = useTranslation()
  const [v, setV] = useState(job.notes)
  const save = useRef(a.edit.mutateAsync)
  save.current = a.edit.mutateAsync
  const [auto] = useState(() => notesAutosave(notes => save.current({ notes })))
  // A refetch must not overwrite what's being typed or saved.
  useEffect(() => {
    if (!auto.busy()) setV(job.notes)
  }, [job.notes, auto])
  // Leaving the job (or the page) saves the last words at once.
  useEffect(() => () => auto.flush(), [auto])
  return (
    <Section title={t('My notes')} hint={job.notes ? undefined : t('Saved as you type')} open={!!job.notes}>
      <Textarea
        value={v}
        aria-label={t('My notes')}
        placeholder={t('Who you talked to, what to ask, anything to remember')}
        className="min-h-24"
        onChange={e => {
          setV(e.target.value)
          auto.typed(e.target.value)
        }}
      />
    </Section>
  )
}

/**
 * Gmail preview + one reviewed send (owner/local only). The owner approved
 * sending ONE reviewed email behind a separate explicit confirmation on
 * the board: the exact preview (recipient, subject, body, CV PDF) is
 * frozen when the confirmation opens and sent as-is, bound by its
 * preview_key + content_hash. No auto-retry: an unknown delivery
 * (blocked) tells the user to check Gmail Sent instead of sending again.
 * The mailto button above stays. Connecting happens in the CLI
 * (`braveduck gmail connect`).
 */
function GmailPreviewBlock({ job, a, draft }: { job: Job; a: JobActions; draft: Draft }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const [open, setOpen] = useState(false)
  const [cv, setCv] = useState<'base' | 'tailored' | ''>('')
  const [frozen, setFrozen] = useState<GmailPreview | null>(null)
  const [sentAt, setSentAt] = useState('')
  const setup = useQuery({ queryKey: Q.setup, queryFn: S.setup })
  const hosted = hostedOf(setup.data)
  const eligible = !!setup.data && (!hosted || hosted.owner)
  const saved = draftOf(job)
  const dirty = draft.to !== saved?.to || draft.subject !== saved.subject || draft.body !== saved.body
  const active = open && eligible && !dirty
  useEffect(() => {
    if (dirty) {
      setOpen(false)
      setFrozen(null)
    }
  }, [dirty])
  const [uncertain, setUncertain] = useState(false)
  const status = useQuery({ queryKey: ['gmail-status'], queryFn: getGmailStatus, enabled: active })
  const preview = useQuery({
    queryKey: ['gmail-preview', job.id, cv, job.draft_email, job.cv_version],
    queryFn: () => getGmailPreview(job.id, cv),
    enabled: active,
    refetchOnWindowFocus: false,
    refetchOnReconnect: false,
    retry: false,
    gcTime: 0,
  })
  const send = useMutation({
    retry: false,
    networkMode: 'always',
    mutationFn: (p: GmailPreview) =>
      sendGmailPreview(job.id, { preview_key: p.preview_key, content_hash: p.content_hash, cv: p.cv.source, confirmed: true }),
    onSuccess: r => {
      setSentAt(r.sent_at)
      setFrozen(null)
      toast.success(t('Gmail accepted the email. Message ID {id}', { id: r.message_id }))
      if (r.job_changed) toast.warning(t('The job changed during delivery. Check its status.'))
      jobChanged(qc, job.id)
    },
    onError: (e: Error) => {
      setFrozen(null)
      if (!(e instanceof ApiError) || e.body.code === 'gmail_unknown' || e.status >= 500) {
        setUncertain(true)
        toast.warning(t('Delivery is not confirmed. Check Gmail Sent before taking any further action.'))
      } else {
        toast.error(e.body.code === 'gmail_stale' ? t('The review expired or changed. Open a new preview.') : t(e.message))
        setOpen(false)
      }
    },
  })
  // Hosted non-owner: Gmail is the owner's own account, hide entirely.
  if (!eligible) return null
  // Save edited fields first so the preview is exactly what is on screen.
  const openPreview = async () => {
    try {
      if (dirty) await a.draft.save.mutateAsync(draft)
      setOpen(true)
    } catch {
      /* save error already toasted by the mutation */
    }
  }
  if (!active) {
    return (
      <Button variant="outline" className="h-11" onClick={openPreview} disabled={a.draft.save.isPending}>
        <Mail />
        {dirty ? t('Save changes and preview') : t('Preview with Gmail')}
      </Button>
    )
  }
  const p = preview.data
  const canSend = !!p && !!status.data?.connected && !preview.isFetching && !preview.isError && !uncertain && p.connected && !p.blocked && (job.status === 'saved' || job.status === 'waiting') && !send.isPending && !sentAt
  const shown = frozen ?? p
  return (
    <div className="min-w-0 space-y-2 rounded-xl border border-dashed p-3 text-sm wrap-anywhere">
      <p className="font-medium">{t('Gmail preview')}</p>
      <p className="text-muted-foreground">
        {status.data?.connected
          ? t('Gmail connected. Nothing is sent until you confirm the exact preview below.')
          : status.data?.configured
            ? t('Gmail not connected. Run `braveduck gmail connect` on this computer to connect.')
            : t('Gmail not configured on this computer (see docs/gmail-connect.md).')}
      </p>
      <div className="flex flex-wrap gap-2" role="group" aria-label={t('CV to attach')}>
        {(['', 'base', 'tailored'] as const).map(src => (
          <Button key={src || 'auto'} variant={cv === src ? 'default' : 'outline'} className="h-9"
            disabled={!!frozen || send.isPending || !!sentAt}
            onClick={() => setCv(src)}>
            {src === 'base' ? t('My main CV') : src === 'tailored' ? t('CV for this job') : t('Automatic')}
          </Button>
        ))}
      </div>
      {preview.isPending ? (
        <p className="text-muted-foreground">{t('Loading…')}</p>
      ) : preview.isError ? (
        <p className="text-destructive">{t((preview.error as Error).message)}</p>
      ) : shown ? (
        <dl className="grid min-w-0 gap-1">
          <div><dt className="inline font-medium">{t('To')}: </dt><dd className="inline">{shown.to}</dd></div>
          <div><dt className="inline font-medium">{t('Subject')}: </dt><dd className="inline">{shown.subject}</dd></div>
          <div className="whitespace-pre-wrap rounded-lg bg-muted/50 p-2">{shown.body}</div>
          <div>
            <dt className="inline font-medium">{t('Attachment')}: </dt>
            <dd className="inline">
              {shown.cv.name} ({Math.max(1, Math.round(shown.cv.size / 1024))} KB)
              {shown.cv.version ? ` · ${t('Version {n}', { n: shown.cv.version })}` : ''}
            </dd>
          </div>
          <Button variant="outline" className="w-fit max-w-full" onClick={() =>
            download(`/jobs/${job.id}/gmail-preview.pdf`, shown.cv.name, shown.preview_key).catch((e: Error) => toast.error(t(e.message)))}>
            <Download /> {t('Download the reviewed PDF')}
          </Button>
          <div className="break-all text-xs text-muted-foreground">
            SHA-256 {shown.cv.sha256} · {t('Content hash')} {shown.content_hash}
          </div>
        </dl>
      ) : null}
      {(p?.blocked || uncertain) && !sentAt && (
        <p className="font-medium text-destructive">
          {t('Delivery unknown for this preview. Check Gmail Sent before doing anything else — do not send again.')}
        </p>
      )}
      {sentAt ? (
        <p className="font-medium text-success">{t('✓ Sent via Gmail at {time}.', { time: sentAt })}</p>
      ) : (
        <div className="flex flex-wrap gap-2">
          <Button className="h-11" disabled={!canSend} onClick={() => p && setFrozen(p)}>
            <Mail />
            {t('Review and send via Gmail…')}
          </Button>
          <Button variant="quiet" className="h-9" disabled={send.isPending} onClick={() => setOpen(false)}>{t('Close preview')}</Button>
          {status.data?.connected && (
            <Button variant="quiet" className="h-9" disabled={send.isPending} onClick={() =>
              disconnectGmail().then(() => { setOpen(false); return status.refetch() }).catch((e: Error) => toast.error(t(e.message)))}>
              {t('Disconnect Gmail')}
            </Button>
          )}
        </div>
      )}
      {p && !status.data?.connected && !p.blocked && !uncertain && (
        <p className="text-muted-foreground">{t('Connect Gmail to send from here; the mail app button above still works.')}</p>
      )}
      {p && job.status !== 'saved' && job.status !== 'waiting' && !sentAt && (
        <p className="text-muted-foreground">{t('Gmail send is only available while the job is Saved or Ready to apply.')}</p>
      )}
      <AlertDialog open={!!frozen} onOpenChange={o => { if (!o && !send.isPending) setFrozen(null) }}>
        <AlertDialogContent className="max-h-dvh overflow-y-auto wrap-anywhere">
          <AlertDialogHeader>
            <AlertDialogTitle>{t('Send this exact email via Gmail?')}</AlertDialogTitle>
            <AlertDialogDescription>
              {frozen && (
                <>
                  {t('To')}: {frozen.to}
                  <br />
                  {t('Subject')}: {frozen.subject}
                  <br />
                  {t('Attachment')}: {frozen.cv.name}
                  <br />
                  {t('This sends once, exactly as previewed. It cannot be undone.')}
                </>
              )}
            </AlertDialogDescription>
          </AlertDialogHeader>
          {frozen && <div className="max-h-48 overflow-auto whitespace-pre-wrap rounded-lg bg-muted/50 p-2 text-sm">{frozen.body}</div>}
          <AlertDialogFooter>
            <AlertDialogCancel className="h-11" disabled={send.isPending}>{t('Not yet')}</AlertDialogCancel>
            <AlertDialogAction className="h-11" disabled={!canSend || frozen?.preview_key !== p?.preview_key}
              onClick={e => { e.preventDefault(); if (frozen && canSend && frozen.preview_key === p?.preview_key) send.mutate(frozen) }}>
              {send.isPending ? t('Sending…') : t('Send this email now')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}

function EmailDraft({ job, a, d }: { job: Job; a: JobActions; d: Draft }) {
  const { t } = useTranslation()
  const [v, setV] = useState(d)
  const [asking, setAsking] = useState(false)
  const [discard, setDiscard] = useState(false)
  // A new draft (from the AI) replaces what is shown; a refetch of the same one doesn't.
  useEffect(() => setV({ to: d.to, subject: d.subject, body: d.body }), [d.to, d.subject, d.body])
  const sent = job.draft_status === 'sent'
  const send = () =>
    a.draft.save.mutate(v, {
      onSuccess: () => {
        location.href = mailto(v)
        setTimeout(() => setAsking(true), 1500)
      },
    })
  return (
    <div className="space-y-2">
      <label className="grid gap-1 text-sm font-medium">
        {t('To')}
        <Input value={v.to} readOnly={sent} placeholder="hr@company.com" onChange={e => setV({ ...v, to: e.target.value })} className="h-11" />
      </label>
      <label className="grid gap-1 text-sm font-medium">
        {t('Subject')}
        <Input value={v.subject} readOnly={sent} onChange={e => setV({ ...v, subject: e.target.value })} className="h-11" />
      </label>
      <label className="grid gap-1 text-sm font-medium">
        {t('Email')}
        <Textarea value={v.body} readOnly={sent} onChange={e => setV({ ...v, body: e.target.value })} className="min-h-40" />
      </label>
      {sent ? (
        <p className="font-medium text-success">{t('✓ Sent (you said you sent it).')}</p>
      ) : (
        <>
          <p className="text-sm text-muted-foreground">{t('Attach the CV for this job in your mail app before you send it.')}</p>
          <div className="flex flex-wrap gap-2">
            <Button className="h-11" onClick={send}>
              <Mail />
              {t('Send from my mail app')}
            </Button>
            <Button variant="outline" className="h-11" onClick={() => a.askAI.mutate({ kind: 'draft', notes: job.draft_notes })}>
              {t('Write it again')}
            </Button>
            <Button variant="quiet" onClick={() => setDiscard(true)}>
              {t('Discard')}
            </Button>
          </div>
          <GmailPreviewBlock key={job.id} job={job} a={a} draft={v} />
        </>
      )}
      <AlertDialog open={asking} onOpenChange={setAsking}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('Did you send the email?')}</AlertDialogTitle>
            <AlertDialogDescription>{t('If you did, braveduck marks it sent and moves the job to Applied.')}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel className="h-11">{t('Not yet')}</AlertDialogCancel>
            <AlertDialogAction className="h-11" onClick={() => a.draft.sent.mutate()}>
              {t('Yes, I sent it')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
      <AlertDialog open={discard} onOpenChange={setDiscard}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('Discard this email?')}</AlertDialogTitle>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel className="h-11">{t('Cancel')}</AlertDialogCancel>
            <AlertDialogAction variant="destructive" className="h-11" onClick={() => a.draft.reject.mutate()}>
              {t('Discard')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  )
}

/** The CV and the email for this job (before and right after applying). */
export function Documents({ job, a }: { job: Job; a: JobActions }) {
  const { t } = useTranslation()
  const [tailoring, setTailoring] = useState(false)
  const [notes, setNotes] = useState(job.draft_notes)
  const d = draftOf(job)
  const cvReady = job.cv_status === CVReady
  const hint = [cvReady ? t('CV ready') : '', d ? (job.draft_status === 'sent' ? t('email sent') : t('email ready')) : '']
    .filter(Boolean)
    .join(' · ')
  return (
    <Section title={t('CV and email for this job')} hint={hint || t('Have your AI write them')}>
      <div className="space-y-2 rounded-xl border p-4">
        <h3 className="font-semibold">{t('CV for this job')}</h3>
        <p className="text-muted-foreground">
          {cvReady
            ? t('Version {n} · {date}', {
                n: job.cv_version,
                date: new Date(job.cv_generated_at).toLocaleString(locale(), { dateStyle: 'short', timeStyle: 'short' }),
              })
            : t('Not written yet. Without one, your main CV is used.')}
        </p>
        <div className="flex flex-wrap gap-2">
          {cvReady && (
            <Button
              variant="outline"
              className="h-11"
              onClick={() => download(`/jobs/${job.id}/cv.pdf`, `cv-job-${job.id}.pdf`).catch((e: Error) => toast.error(t(e.message)))}
            >
              <Download />
              {t('Download the PDF')}
            </Button>
          )}
          <Button className="h-11" onClick={() => setTailoring(true)}>
            <FilePen />
            {t('Tailor CV')}
          </Button>
          <Button variant="outline" className="h-11" onClick={() => a.askAI.mutate({ kind: 'cv' })}>
            <Sparkles />
            {cvReady ? t('Ask your AI to improve it') : t('Ask your AI to tailor it')}
          </Button>
        </div>
        {tailoring && (
          <Suspense fallback={null}>
            <CVEditor open={tailoring} onOpenChange={setTailoring} job={job} />
          </Suspense>
        )}
      </div>
      <div className="space-y-2 rounded-xl border p-4">
        <h3 className="font-semibold">{t('Email to the company')}</h3>
        {d ? (
          <EmailDraft job={job} a={a} d={d} />
        ) : (
          <>
            <Textarea
              value={notes}
              onChange={e => setNotes(e.target.value)}
              aria-label={t('Notes for your AI')}
              placeholder={t('Anything your AI should know (tone, what to stress)… optional')}
              className="min-h-20"
            />
            <Button variant="outline" className="h-11" onClick={() => a.askAI.mutate({ kind: 'draft', notes })}>
              <Sparkles />
              {t('Ask your AI to write it')}
            </Button>
          </>
        )}
      </div>
    </Section>
  )
}

/** The posting's own words: the summary and the skills it asks for. */
export function AboutJob({ job }: { job: Job }) {
  const { t } = useTranslation()
  const points = job.jd_ai_summary.split('\n').map(s => s.replace(/^\s*[-•*]\s*/, '').trim()).filter(Boolean)
  const skills = job.skills.split(',').map(s => s.trim()).filter(Boolean)
  const imageText = job.image_text?.trim()
  if (!points.length && !job.jd_summary && !skills.length && !imageText) return null
  return (
    <Section title={t('About the job')}>
      {points.length ? (
        <ul className="list-disc space-y-1 pl-5 text-body">
          {points.map(p => (
            <li key={p}>{p}</li>
          ))}
        </ul>
      ) : (
        <p className="text-body whitespace-pre-line">{job.jd_summary}</p>
      )}
      {imageText && (
        <div className="space-y-1">
          <h4 className="text-sm font-semibold text-muted-foreground">{t('Text from images (machine-read)')}</h4>
          <p className="text-body whitespace-pre-wrap break-words">{imageText}</p>
        </div>
      )}
      {skills.length > 0 && (
        <div className="flex flex-wrap gap-1.5">
          {skills.map(s => (
            <span key={s} className="rounded-full bg-muted px-3 py-1 text-sm">
              {s}
            </span>
          ))}
        </div>
      )}
    </Section>
  )
}

/** With A/B rating on: the challengers' verdicts, and asking one that hasn't rated. */
export function OtherRatings({ job, a }: { job: Job; a: JobActions }) {
  const { t } = useTranslation()
  const cfg = useQuery({ queryKey: ['rating-config'], queryFn: getRatingConfig })
  if (!cfg.data?.ab_mode) return null
  const others = cfg.data.models.filter(m => m !== cfg.data.default_model)
  const rated = others.filter(m => job.ratings?.[m] && job.ratings[m].letter && job.ratings[m].letter !== '...' && job.ratings[m].letter !== '✕')
  const missing = others.filter(m => !rated.includes(m))
  return (
    <Section title={t('Other AI ratings')} hint={rated.length ? undefined : t('No other AI has rated this job yet.')}>
      {rated.map(m => (
        <div key={m} className="rounded-lg border p-3">
          <b>
            {m}: {job.ratings![m].letter} {job.ratings![m].score.toLocaleString(locale())}
          </b>
          <p className="text-muted-foreground">{job.ratings![m].reasoning}</p>
        </div>
      ))}
      <div className="flex flex-wrap gap-2">
        {missing.map(m => (
          <Button key={m} variant="outline" className="h-10" onClick={() => a.askAI.mutate({ kind: 'rate', model: m })}>
            {t('Ask {model}', { model: m })}
          </Button>
        ))}
      </div>
    </Section>
  )
}
