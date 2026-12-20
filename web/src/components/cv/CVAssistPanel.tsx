// AI Tailor CV panel in the editor: capabilities, exact-data preview,
// explicit Send, review, Apply selected. Nothing is sent before Send;
// selections live in memory only and are bound to the review identity
// and the editor content generation they were requested for.
import { useCallback, useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { ApiError } from '@/lib/api'
import type { CVDocument } from '@/lib/cvBuilder'
import {
  checkAssistReview,
  getCapabilities,
  previewAssist,
  suggestAssist,
  type AssistAction,
  type AssistLanguage,
  type BulletTargetInput,
  type CVAssistCapabilities,
  type CVAssistPreview,
  type CVAssistResult,
} from '@/lib/cvAssist'
import type { ReviewSuggestion } from '@/lib/cvAssistReview'
import { CVAssistReview, type ReviewLang } from './CVAssistReview'
import { Button } from '@/components/ui/button'
import { lang } from '@/lib/i18n'

export interface AssistExternalRequest {
  action: AssistAction
  bulletTarget?: BulletTargetInput
  nonce: number
}

type Phase = 'idle' | 'preparing' | 'preview' | 'sending' | 'review' | 'checking' | 'failed'

export function CVAssistPanel({
  jobId,
  source,
  contentGen,
  ensureSaved,
  onApplySelected,
  externalRequest,
}: {
  jobId?: number
  source: string
  contentGen: number
  ensureSaved: () => Promise<{ document: CVDocument; revision: number } | null>
  onApplySelected: (selected: ReviewSuggestion[], expectedGen: number) => boolean
  externalRequest?: AssistExternalRequest | null
}) {
  const { t } = useTranslation()
  const reviewLang: ReviewLang = lang === 'vi' ? 'vi' : 'en'
  const [caps, setCaps] = useState<CVAssistCapabilities | null>(null)
  const [phase, setPhase] = useState<Phase>('idle')
  const [language, setLanguage] = useState<AssistLanguage>('preserve')
  const [action, setAction] = useState<AssistAction>(jobId ? 'tailor' : 'review')
  const [preview, setPreview] = useState<CVAssistPreview | null>(null)
  const [kept, setKept] = useState<Record<string, boolean>>({})
  const [result, setResult] = useState<CVAssistResult | null>(null)
  const [error, setError] = useState('')
  const [boundGen, setBoundGen] = useState<number | null>(null)
  const abort = useRef<AbortController | null>(null)
  const requestSeq = useRef(0)
  const bulletTarget = useRef<BulletTargetInput | undefined>(undefined)

  useEffect(() => {
    const ctl = new AbortController()
    getCapabilities(ctl.signal)
      .then(setCaps)
      .catch(() => setCaps(null))
    return () => ctl.abort()
  }, [])

  // Cancel in-flight work on unmount; late results are ignored by seq.
  useEffect(
    () => () => {
      abort.current?.abort()
      requestSeq.current += 1
    },
    [],
  )

  const stale = boundGen !== null && boundGen !== contentGen && (phase === 'preview' || phase === 'review' || phase === 'checking')

  const startPreview = useCallback(
    async (nextAction: AssistAction, selection?: string[]) => {
      const seq = ++requestSeq.current
      abort.current?.abort()
      const ctl = new AbortController()
      abort.current = ctl
      const languageAtStart = language
      setPhase('preparing')
      setError('')
      setResult(null)
      try {
        const saved = await ensureSaved()
        if (seq !== requestSeq.current) return
        if (!saved) {
          setPhase('idle')
          return
        }
        setBoundGen(contentGen)
        const out = await previewAssist(
          jobId,
          {
            action: nextAction,
            language: languageAtStart,
            source,
            document: saved.document,
            revision: saved.revision,
            selection,
            bulletTarget: bulletTarget.current,
          },
          ctl.signal,
        )
        if (seq !== requestSeq.current) return
        setPreview(out)
        setKept(Object.fromEntries(out.items.map((i) => [i.ref, true])))
        setPhase('preview')
      } catch (e) {
        if (seq !== requestSeq.current || (e instanceof DOMException && e.name === 'AbortError')) return
        setError(e instanceof ApiError ? e.message : t('AI Tailor CV is unavailable right now.'))
        setPhase('failed')
      }
    },
    [contentGen, ensureSaved, jobId, language, source, t],
  )

  // Focused bullet action from the editor's bullet list.
  const lastNonce = useRef(0)
  useEffect(() => {
    if (!externalRequest || externalRequest.nonce === lastNonce.current) return
    lastNonce.current = externalRequest.nonce
    bulletTarget.current = externalRequest.bulletTarget
    setAction(externalRequest.action)
    void startPreview(externalRequest.action)
  }, [externalRequest, startPreview])

  const send = async () => {
    if (!preview?.preview_id || stale) return
    const seq = ++requestSeq.current
    abort.current?.abort()
    const ctl = new AbortController()
    abort.current = ctl
    setPhase('sending')
    setError('')
    try {
      const out = await suggestAssist(jobId, preview.preview_id, ctl.signal)
      if (seq !== requestSeq.current) return
      setResult(out)
      setPhase('review')
      setCaps((c) => (c ? { ...c, remaining: out.remaining } : c))
    } catch (e) {
      if (seq !== requestSeq.current || (e instanceof DOMException && e.name === 'AbortError')) return
      setError(e instanceof ApiError ? e.message : t('AI Tailor CV is unavailable right now.'))
      setPhase('failed')
      setPreview(null)
    }
  }

  const cancel = () => {
    requestSeq.current += 1
    abort.current?.abort()
    setPhase('idle')
    setPreview(null)
    setResult(null)
    setBoundGen(null)
    bulletTarget.current = undefined
  }

  const apply = async (selected: ReviewSuggestion[]) => {
    if (phase !== 'review' || !result || stale || boundGen === null) return
    const seq = ++requestSeq.current
    const ctl = new AbortController()
    abort.current = ctl
    setPhase('checking')
    try {
      await checkAssistReview(jobId, result.review_id, ctl.signal)
    } catch (e) {
      if (seq !== requestSeq.current) return
      if (e instanceof ApiError && e.status === 409) {
        setError(t('The CV or job changed, or the review expired. Request a fresh review.'))
        setResult(null)
        setPreview(null)
        setPhase('failed')
      } else {
        setPhase('review')
        toast.error(t('Could not verify the CV and job. No changes were applied. Try again.'))
      }
      return
    }
    if (seq !== requestSeq.current) return
    if (onApplySelected(selected, boundGen)) {
      toast.success(t('Selected suggestions applied. One undo restores the previous document.'))
      cancel()
    } else {
      setPhase('review')
      toast.error(t('These suggestions no longer match the CV. Request a fresh review.'))
    }
  }

  if (!caps) return null
  if (!caps.enabled) {
    return (
      <div className="space-y-2 rounded-xl border p-4">
        <h3 className="font-semibold">{t('AI Tailor CV')}</h3>
        <p className="text-muted-foreground">
          {t('AI Tailor CV is not enabled on this board. Ask your AI and the local checks still work.')}
        </p>
      </div>
    )
  }

  const keptRefs = preview ? preview.items.filter((i) => kept[i.ref]).map((i) => i.ref) : []
  const selectionChanged = preview !== null && keptRefs.length !== preview.items.length

  return (
    <div className="space-y-3 rounded-xl border p-4">
      <h3 className="font-semibold">{jobId ? t('AI Tailor CV') : t('Review CV with AI')}</h3>
      <p className="text-sm text-muted-foreground">
        {t('Model: {model}. Remaining today: {n}. Nothing is sent until you review the exact data and choose Send for suggestions.', {
          model: caps.model ?? '',
          n: caps.remaining,
        })}
      </p>
      <label className="block space-y-1">
        <span className="text-small text-muted-foreground">{t('Suggestion language')}</span>
        <select
          className="h-11 rounded-lg border bg-background px-3"
          value={language}
          disabled={phase !== 'idle' && phase !== 'failed'}
          aria-label={t('Suggestion language')}
          onChange={(e) => setLanguage(e.target.value as AssistLanguage)}
        >
          <option value="preserve">{t('Keep each passage language')}</option>
          <option value="en">English</option>
          <option value="vi">Tiếng Việt</option>
        </select>
      </label>

      {phase === 'idle' || phase === 'failed' ? (
        <div className="space-y-2">
          {error && (
            <p role="alert" className="text-sm">
              {error}
            </p>
          )}
          <Button
            variant="outline"
            className="h-10"
            onClick={() => {
              bulletTarget.current = undefined
              const next = jobId ? 'tailor' : 'review'
              setAction(next)
              void startPreview(next)
            }}
          >
            {jobId ? t('AI Tailor CV') : t('Review CV with AI')}
          </Button>
        </div>
      ) : null}

      {phase === 'preparing' && <p aria-live="polite">{t('Preparing the exact data for your review…')}</p>}

      {phase === 'preview' && preview && (
        <div className="space-y-3">
          <p className="text-sm">
            {t('Suggestion language')}: {preview.language === 'vi' ? 'Tiếng Việt' : preview.language === 'en' ? 'English' : t('Keep each passage language')}
          </p>
          <p className="text-sm">
            {t('Review exactly what will be sent. The gateway runs on this machine, but the selected provider may process this text externally. Remove anything you do not want to send.')}
          </p>
          {preview.oversized && (
            <p role="alert" className="text-sm">
              {t('This is too much text for one request ({cv} CV characters, {jd} job characters). Untick some items, then update the preview. Nothing is truncated silently.', {
                cv: preview.cv_code_points,
                jd: preview.jd_code_points,
              })}
            </p>
          )}
          {stale && (
            <p role="alert" className="text-sm">
              {t('The CV changed after this preview. Preview again before sending.')}
            </p>
          )}
          <ul className="max-h-96 space-y-2 overflow-y-auto">
            {preview.items.map((item) => (
              <li key={item.ref} className="rounded-md border p-2">
                <label className="flex items-start gap-2 text-sm">
                  <input
                    type="checkbox"
                    className="mt-1"
                    checked={!!kept[item.ref]}
                    aria-label={`${t('Include in request')} ${item.ref}`}
                    onChange={() => setKept((k) => ({ ...k, [item.ref]: !k[item.ref] }))}
                  />
                  <span>
                    <span className="font-medium">
                      {item.ref} · {item.label}
                    </span>
                    <span className="block break-words text-muted-foreground">{item.text}</span>
                  </span>
                </label>
              </li>
            ))}
          </ul>
          <ul className="list-disc space-y-1 pl-5 text-sm text-muted-foreground">
            {preview.exclusions.map((x) => (
              <li key={x}>{x}</li>
            ))}
          </ul>
          <div className="flex flex-wrap gap-2">
            {(selectionChanged || preview.oversized) && (
              <Button variant="outline" className="h-10" onClick={() => void startPreview(action, keptRefs)}>
                {t('Update preview')}
              </Button>
            )}
            <Button
              className="h-10"
              disabled={!preview.preview_id || preview.oversized || stale || selectionChanged}
              onClick={() => void send()}
            >
              {t('Send for suggestions')}
            </Button>
            <Button variant="outline" className="h-10" onClick={cancel}>
              {t('Cancel')}
            </Button>
          </div>
        </div>
      )}

      {phase === 'sending' && (
        <div className="space-y-2">
          <p aria-live="polite">{t('Waiting for suggestions…')}</p>
          <Button variant="outline" className="h-10" onClick={cancel}>
            {t('Cancel')}
          </Button>
        </div>
      )}

      {(phase === 'review' || phase === 'checking') && result && (
        <div className="space-y-3">
          {stale ? (
            <p role="alert" className="text-sm">
              {t('The CV changed after these suggestions were requested, so they cannot be applied. Request a fresh review.')}
            </p>
          ) : (
            <fieldset className="min-w-0" disabled={phase === 'checking'}>
              <CVAssistReview
                reviewId={result.review_id}
                lang={reviewLang}
                suggestions={result.suggestions.map((s) => ({
                  id: s.target_ref,
                  original: s.original,
                  replacement: s.replacement,
                  reason: s.reason,
                  evidence: s.evidence,
                  target: {
                    kind: s.target.kind ?? '',
                    section_id: s.target.section_id,
                    item_id: s.target.item_id,
                    bullet_index: s.target.bullet_index,
                    original_fingerprint: s.target.original_fingerprint,
                  },
                }))}
                requirements={result.requirements}
                questions={result.questions}
                findings={result.findings}
                onCancel={cancel}
                onApply={(selected) => void apply(selected)}
              />
            </fieldset>
          )}
          {phase === 'checking' && !stale && (
            <p aria-live="polite">{t('Checking the CV and job…')}</p>
          )}
          {(stale || phase === 'checking') && (
            <Button variant="outline" className="h-10" onClick={cancel}>
              {t('Cancel')}
            </Button>
          )}
        </div>
      )}
    </div>
  )
}
