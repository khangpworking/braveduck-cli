// Your profile: what every job is rated against. A short form (tags,
// choices, pay) by default; the whole Markdown file for whoever wants it.
// The server writes only the lines the form owns, and every field the form
// doesn't show goes back unchanged.
import { Fragment, useEffect, useRef, useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { ChevronDown, ChevronLeft, ChevronRight, CircleCheck, MapPin } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { usePhone } from '@/lib/usePhone'
import { Q, S, editorBody, guardLeaving, openWindow, profileDirty, type Profile, type ProfileForm, type ProfileOptions } from '@/lib/settings'
import { withDefaults } from '@/lib/money'
import { Button } from '@/components/ui/button'
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from '@/components/ui/collapsible'
import { Progress } from '@/components/ui/progress'
import { Textarea } from '@/components/ui/textarea'
import { confirm } from './Confirm'
import { Body, ChoiceField, Field, Footer, Loading, MoneyField, Problem, Section, TagsField, Win, afterBlur, useErr, useFresh, type WinProps } from './parts'

export function ProfileWindow(p: WinProps) {
  const { t } = useTranslation()
  return (
    <Win {...p} wide title={t('Your profile')} intro={t("Every job is rated against this. Fill in what applies to you, in any language — skip anything you're unsure about.")}>
      <ProfileBody close={() => p.onOpenChange(false)} />
    </Win>
  )
}

function ProfileBody({ close }: { close: () => void }) {
  const { t } = useTranslation()
  const err = useErr()
  const form = useFresh(Q.profileForm, S.profileForm)
  const prof = useFresh(Q.profile, S.profile)
  const failed = form.error ?? prof.error
  // Once loaded, a failed background refetch keeps the editor and its edits.
  const show = editorBody({ loaded: form.ready && prof.ready, failed: !!failed })
  if (show === 'editor' && form.ready && prof.ready) return <ProfileEditor saved={form.data} profile={prof.data} close={close} />
  if (show === 'problem') return <Body><Problem>{t("Couldn't load your profile: {error}", { error: err(failed) })}</Problem></Body>
  return <Body><Loading /></Body>
}

// The editor shows one of two copies of the profile: the form or the whole
// text. Switching saves the one showing, then shows the other (read back
// from the server); a failed save keeps the current one. Closing the window
// or opening another one (Location) with unsaved edits asks first (owner
// decision 2026-12-02).
type Mode = 'form' | 'text'

function ProfileEditor({ saved, profile, close }: {
  saved: { form: ProfileForm; options: ProfileOptions }
  profile: Profile
  close: () => void
}) {
  const { t } = useTranslation()
  const err = useErr()
  const qc = useQueryClient()
  const o = saved.options
  const [mode, setMode] = useState<Mode>('form')
  const [form, setForm] = useState<ProfileForm>(() => ({ ...saved.form, min_pay: withDefaults(saved.form.min_pay) }))
  const [text, setText] = useState(profile.text)
  const [filled, setFilled] = useState(profile.filled)
  const latest = useRef({ form, text, mode })
  latest.current = { form, text, mode }
  // The copies as last saved (or loaded): what "unsaved" is measured from.
  const saved_ = useRef({ form, text })
  useEffect(
    () =>
      guardLeaving(async () => {
        await new Promise<void>(r => afterBlur(r)) // a tag still being typed counts
        if (!profileDirty(saved_.current, latest.current)) return true
        return confirm({
          title: t('Drop your unsaved changes?'),
          body: t("Your profile has changes you haven't saved. Cancel to go back and save them."),
          ok: t('Drop changes'),
          danger: true,
        })
      }),
    [t],
  )
  const set =
    <K extends keyof ProfileForm>(k: K) =>
    (v: ProfileForm[K]) =>
      setForm(f => ({ ...f, [k]: v }))

  // Saves whichever editor is showing, then reads the profile back.
  const save = useMutation({
    mutationFn: async () => {
      const { form, text, mode } = latest.current
      let savedForm = saved_.current.form
      if (mode === 'form') {
        const r = await S.saveProfileForm(form)
        savedForm = { ...r.form, min_pay: withDefaults(r.form.min_pay) }
        setForm(savedForm)
      } else {
        await S.saveProfile(text)
      }
      const p = await S.profile()
      setText(p.text)
      setFilled(p.filled)
      saved_.current = { form: savedForm, text: p.text }
    },
    onSuccess: () => {
      for (const k of [Q.profile, Q.profileForm, Q.setup, Q.cv]) void qc.invalidateQueries({ queryKey: k })
    },
    onError: e => toast.error(t("Couldn't save: {error}", { error: err(e) })),
  })

  const switchMode = () =>
    afterBlur(() =>
      save.mutate(undefined, {
        onSuccess: async () => {
          if (latest.current.mode === 'text') {
            const r = await S.profileForm()
            const f = { ...r.form, min_pay: withDefaults(r.form.min_pay) }
            setForm(f)
            saved_.current = { ...saved_.current, form: f }
          }
          setMode(m => (m === 'form' ? 'text' : 'form'))
        },
      }),
    )

  return (
    <>
      <Body>
        <p className="flex items-start gap-2" role="status">
          {filled ? (
            <>
              <CircleCheck className="mt-0.5 size-5 shrink-0 text-success" />
              {t('Filled in — jobs can be rated against it.')}
            </>
          ) : (
            <span className="font-medium text-warning-strong">{t("Not filled in yet, so jobs can't be rated. Start with the job titles you want.")}</span>
          )}
        </p>
        {mode === 'text' ? (
          <Field label={t('Profile (Markdown)')} hint={t('The whole profile as text (Markdown). Lines inside <!-- --> are hints and are ignored.')} htmlFor="profile-text">
            <Textarea id="profile-text" spellCheck={false} value={text} onChange={e => setText(e.target.value)} code className="min-h-96" />
          </Field>
        ) : (
          <Chunked
            parts={[
              <Fragment key="1">
            <Section title={t('1. What job do you want?')}>
              <TagsField label={t('Job titles')} hint={t("The roles you'd apply for, e.g. Business Analyst, Kế toán.")} value={form.roles} onChange={set('roles')} />
              <ChoiceField label={t('Level')} value={form.seniority} options={o.seniority} onChange={set('seniority')} />
              <ChoiceField label={t('Type of job')} value={form.job_types} options={o.job_types} onChange={set('job_types')} />
              <ChoiceField label={t('Work mode')} value={form.work_modes} options={o.work_modes} onChange={set('work_modes')} />
              <p className="flex flex-wrap items-center gap-x-1 text-small text-muted-foreground">
                <MapPin className="size-4" />
                {t("Where you live and how far you'll travel to work:")}
                <Button variant="link" size="inline" onClick={() => openWindow('location')}>
                  {t('set your location →')}
                </Button>
              </p>
            </Section>
              </Fragment>,
              <Fragment key="2">
            <Section title={t('2. Pay')}>
              <MoneyField label={t("The least you'd accept")} value={form.min_pay} onChange={set('min_pay')} currencies={o.currencies} periods={o.periods} />
            </Section>
              </Fragment>,
              <Fragment key="3">
            <Section title={t('3. Deal-breakers')}>
              <TagsField
                label={t('A job is a "no" if…')}
                hint={t('Saturday work and unstated pay are also flagged on job cards. Anything you add here guides the rating.')}
                value={form.deal_breakers}
                suggestions={o.deal_breakers}
                onChange={set('deal_breakers')}
              />
            </Section>
              </Fragment>,
              <Fragment key="4">
            <Section title={t('4. About you')}>
              <Field label={t('Your experience and skills')} hint={t('Filled in from your CV when you upload one. Edit freely.')} htmlFor="profile-about">
                <Textarea id="profile-about" rows={6} value={form.about_me} onChange={e => set('about_me')(e.target.value)} className="min-h-36" />
              </Field>
            </Section>
              </Fragment>,
              <Fragment key="5">
            <Collapsible>
              <CollapsibleTrigger asChild>
                <Button variant="outline" className="group h-11 w-full justify-between">
                  {t('More (optional)')}
                  <ChevronDown className="transition-transform group-data-[state=open]:rotate-180" />
                </Button>
              </CollapsibleTrigger>
              <CollapsibleContent>
<div className="space-y-5 pt-4">
                <TagsField label={t('Industries you like')} value={form.industries_want} onChange={set('industries_want')} />
                <TagsField label={t('Industries to avoid')} value={form.industries_avoid} onChange={set('industries_avoid')} />
                <TagsField label={t('Languages you can work in')} value={form.languages} suggestions={o.languages} onChange={set('languages')} />
                <Field label={t('Anything else the rater should know')} htmlFor="profile-notes">
                  <Textarea id="profile-notes" rows={3} value={form.notes} onChange={e => set('notes')(e.target.value)} />
                </Field>
              </div>
</CollapsibleContent>
            </Collapsible>
              </Fragment>,
            ]}
          />
        )}
        <Button variant="link" size="inline" className="h-11" disabled={save.isPending} onClick={switchMode}>
          {mode === 'form' ? t('Edit as text instead') : t('Back to the form')}
        </Button>
      </Body>
      <Footer>
        <Button variant="outline" className="h-11" onClick={close}>
          {t('Close')}
        </Button>
        <Button
          className="h-11"
          disabled={save.isPending}
          onClick={() => afterBlur(() => save.mutate(undefined, { onSuccess: () => toast.success(t('Profile saved')) }))}
        >
          {save.isPending ? t('Saving…') : t('Save')}
        </Button>
      </Footer>
    </>
  )
}

/**
 * The form's parts: all on one page on a computer; on a phone one part per
 * screen, with where you are and a button to the next, so a long form is a
 * few short ones.
 */
function Chunked({ parts }: { parts: React.ReactNode[] }) {
  const { t } = useTranslation()
  const phone = usePhone()
  const [step, setStep] = useState(0)
  if (!phone) return <>{parts}</>
  const last = step === parts.length - 1
  return (
    <div className="space-y-4" data-chunked>
      <div className="space-y-1">
        <p className="text-sm font-medium text-muted-foreground">{t('Part {n} of {total}', { n: step + 1, total: parts.length })}</p>
        <Progress value={((step + 1) / parts.length) * 100} aria-label={t('Part {n} of {total}', { n: step + 1, total: parts.length })} />
      </div>
      {parts[step]}
      <div className="grid grid-cols-2 gap-2">
        <Button variant="outline" disabled={step === 0} onClick={() => setStep(n => n - 1)}>
          <ChevronLeft />
          {t('Back')}
        </Button>
        <Button variant={last ? 'outline' : 'default'} disabled={last} onClick={() => setStep(n => n + 1)}>
          {t('Next')}
          <ChevronRight />
        </Button>
      </div>
    </div>
  )
}
