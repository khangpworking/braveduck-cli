// The folded parts of a job: notes, the CV and email for it, the posting
// itself, and what other AIs thought. Closed until wanted, so the job reads
// short.
import { lazy, Suspense, useEffect, useRef, useState } from 'react'
import { ChevronRight, Download, FilePen, Mail, Sparkles } from 'lucide-react'
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import type { Job } from '@/lib/api'
import { CVReady } from '@/lib/gen/jobs'
import { notesAutosave } from '@/lib/jobEdit'
import { disconnectGmail, download, draftOf, getGmailPreview, getGmailStatus, getRatingConfig, mailto, type Draft } from '@/lib/jobApi'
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
 * Gmail preview (owner/local, read-only): exactly what would be sent —
 * recipient, subject, body and the CV PDF (base or tailored), bound by a
 * content hash. There is no send button: braveduck never sends email
 * (R-DOC05); the mailto button above stays the way to send. Connecting
 * happens in the CLI (`braveduck gmail connect`).
 */
function GmailPreviewBlock({ job, dirty, onSave }: { job: Job; dirty: boolean; onSave: () => void }) {
  const { t } = useTranslation()
  const [open, setOpen] = useState(false)
  const [cv, setCv] = useState<'base' | 'tailored' | ''>('')
  useEffect(() => {
    if (dirty) setOpen(false)
  }, [dirty])
  const status = useQuery({ queryKey: ['gmail-status'], queryFn: getGmailStatus, enabled: open })
  const preview = useQuery({
    queryKey: ['gmail-preview', job.id, cv, job.draft_email, job.cv_version],
    queryFn: () => getGmailPreview(job.id, cv),
    enabled: open,
  })
  if (!open) {
    return (
      <div className="space-y-1">
        <Button variant="outline" className="h-11" onClick={() => dirty ? onSave() : setOpen(true)}>
        <Mail />
          {dirty ? t('Save changes and preview') : t('Preview with Gmail')}
        </Button>
        {dirty && <p className="text-sm text-muted-foreground">{t('Save your edited email before previewing it.')}</p>}
      </div>
    )
  }
  const p = preview.data
  return (
    <div className="space-y-2 rounded-xl border border-dashed p-3 text-sm">
      <p className="font-medium">{t('Gmail preview — nothing is sent')}</p>
      <p className="text-muted-foreground">
        {status.data?.connected
          ? t('Gmail connected. braveduck still never sends email; send from your own mail app.')
          : status.data?.configured
            ? t('Gmail not connected. Run `braveduck gmail connect` on this computer to connect.')
            : t('Gmail not configured on this computer (see docs/gmail-connect.md).')}
      </p>
      <div className="flex flex-wrap gap-2" role="group" aria-label={t('CV to attach')}>
        {(['', 'base', 'tailored'] as const).map(src => (
          <Button key={src || 'auto'} variant={cv === src ? 'default' : 'outline'} className="h-9"
            onClick={() => setCv(src)}>
            {src === 'base' ? t('My main CV') : src === 'tailored' ? t('CV for this job') : t('Automatic')}
          </Button>
        ))}
      </div>
      {preview.isPending ? (
        <p className="text-muted-foreground">{t('Loading…')}</p>
      ) : preview.isError ? (
        <p className="text-destructive">{t((preview.error as Error).message)}</p>
      ) : p ? (
        <dl className="grid gap-1">
          <div><dt className="inline font-medium">{t('To')}: </dt><dd className="inline">{p.to}</dd></div>
          <div><dt className="inline font-medium">{t('Subject')}: </dt><dd className="inline">{p.subject}</dd></div>
          <div className="whitespace-pre-wrap rounded-lg bg-muted/50 p-2">{p.body}</div>
          <div>
            <dt className="inline font-medium">{t('Attachment')}: </dt>
            <dd className="inline">
              {p.cv.name} ({Math.max(1, Math.round(p.cv.size / 1024))} KB)
              {p.cv.version ? ` · ${t('Version {n}', { n: p.cv.version })}` : ''}
            </dd>
          </div>
          <div className="break-all text-xs text-muted-foreground">
            SHA-256 {p.cv.sha256} · {t('Content hash')} {p.content_hash}
          </div>
        </dl>
      ) : null}
      <div className="flex flex-wrap gap-2">
        <Button variant="quiet" className="h-9" onClick={() => setOpen(false)}>{t('Close preview')}</Button>
        {status.data?.connected && (
          <Button variant="quiet" className="h-9" onClick={() =>
            disconnectGmail().then(() => status.refetch()).catch((e: Error) => toast.error(t(e.message)))}>
            {t('Disconnect Gmail')}
          </Button>
        )}
      </div>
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
  const dirty = v.to !== d.to || v.subject !== d.subject || v.body !== d.body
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
          <GmailPreviewBlock job={job} dirty={dirty} onSave={() => a.draft.save.mutate(v)} />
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
  if (!points.length && !job.jd_summary && !skills.length) return null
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
