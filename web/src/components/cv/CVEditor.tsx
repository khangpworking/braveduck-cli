// The structured CV editor: master CV and per-job tailored copies.
// Drafts autosave with revision checking; only "Save version" freezes a
// job version. The exact PDF preview is rendered by the server.
import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import {
  ArrowDown, ArrowUp, Download, Eye, EyeOff, FileText, History as HistoryIcon,
  Plus, Redo2, Trash2, Undo2, Upload,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { ApiError, jobChanged, type Job } from '@/lib/api'
import {
  Autosaver, History, blankItem, blankSection, commitDraft, estimatePages, exportDoc,
  getJobDraft, getMasterCV, getVersion, importJSON, importText, importUploaded, keywordCheck, listVersions,
  localJSONBlob, move, pdfText, newId, previewHTML, previewPDF, sameDocument, saveBlob, saveJobDraft, saveMasterCV,
  type CVDocState, type CVDocument, type SaveState,
} from '@/lib/cvBuilder'
import { download } from '@/lib/settings'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import {
  AlertDialog, AlertDialogAction, AlertDialogCancel, AlertDialogContent, AlertDialogDescription,
  AlertDialogFooter, AlertDialogHeader, AlertDialogTitle,
} from '@/components/ui/alert-dialog'
import { Body, Footer, Loading, Problem, Win, useErr } from '@/components/settings/parts'
import { CVAssistPanel, type AssistExternalRequest } from './CVAssistPanel'
import { applyAssistSuggestions, fingerprint } from '@/lib/cvAssist'
import type { ReviewSuggestion } from '@/lib/cvAssistReview'

export interface CVEditorProps {
  open: boolean
  onOpenChange: (o: boolean) => void
  /** Set for a job copy; absent edits the master. */
  job?: Job
}

const SECTION_TYPES = ['experience', 'education', 'skills', 'projects', 'certifications', 'languages', 'custom']

export function CVEditor(p: CVEditorProps) {
  const { t } = useTranslation()
  const title = p.job ? t('Tailor CV') : t('Master CV')
  // The editor body registers its guarded close here, so every way out of
  // the window goes through the same unsaved-changes check: the dialog
  // reports the x button, Escape and outside clicks all as
  // onOpenChange(false), and the footer Close button calls it directly.
  const closeGuard = useRef<(() => void) | null>(null)
  const registerClose = useCallback((fn: (() => void) | null) => { closeGuard.current = fn }, [])
  const onOpenChange = (o: boolean) => {
    if (!o && closeGuard.current) closeGuard.current()
    else p.onOpenChange(o)
  }
  return (
    <Win open={p.open} onOpenChange={onOpenChange} title={title} full>
      {p.open && (
        <EditorBody job={p.job} close={() => p.onOpenChange(false)} registerClose={registerClose} />
      )}
    </Win>
  )
}

function EditorBody({ job, close, registerClose }: {
  job?: Job
  close: () => void
  registerClose: (fn: (() => void) | null) => void
}) {
  const { t } = useTranslation()
  const err = useErr()
  const qc = useQueryClient()
  const [source, setSource] = useState<string | null>(job ? null : 'master')
  const [state, setState] = useState<CVDocState | null>(null)
  const [doc, setDoc] = useState<CVDocument | null>(null)
  const [saveState, setSaveState] = useState<SaveState>('saved')
  const [pane, setPane] = useState<'edit' | 'preview'>('edit')
  const [pdfUrl, setPdfUrl] = useState('')
  const [keywords, setKeywords] = useState<{ matched: string[]; missing: string[] } | null>(null)
  const [atsText, setAtsText] = useState<string | null>(null)
  const [importOpen, setImportOpen] = useState(false)
  const [importValue, setImportValue] = useState('')
  const [closePrompt, setClosePrompt] = useState(false)
  const [committed, setCommitted] = useState<{ version: number; document: CVDocument } | null>(null)
  const [committedUnknown, setCommittedUnknown] = useState(false)
  const [jsonImport, setJsonImport] = useState<{ document: CVDocument; fileName: string } | null>(null)
  const [jsonError, setJsonError] = useState('')
  const [aiRequest, setAiRequest] = useState<AssistExternalRequest | null>(null)
  const jsonFile = useRef<HTMLInputElement | null>(null)
  const history = useRef(new History())
  const saver = useRef<Autosaver | null>(null)
  const requestId = useRef(newId('commit'))
  const closing = useRef(false)
  const savingVersion = useRef(false)
  // Bumped on every content change, so exact-preview / ATS / keyword
  // results stay bound to the content they were requested for and late
  // responses for older content are dropped.
  const contentGen = useRef(0)
  const pdfUrlRef = useRef('')
  const committedToken = useRef(0)
  // The newest editor content, for judging a commit response that lands
  // after further edits (the closure's doc is the click-time one).
  const docRef = useRef<CVDocument | null>(null)
  const [, force] = useState(0)

  const clearResults = useCallback(() => {
    contentGen.current += 1
    if (pdfUrlRef.current) {
      URL.revokeObjectURL(pdfUrlRef.current)
      pdfUrlRef.current = ''
    }
    setPdfUrl('')
    setAtsText(null)
    setKeywords(null)
  }, [])

  // Revoke the exact-preview blob URL when the window goes away.
  useEffect(() => () => {
    if (pdfUrlRef.current) URL.revokeObjectURL(pdfUrlRef.current)
  }, [])

  const load = async (src: string) => {
    const out = job ? await getJobDraft(job.id, src) : await getMasterCV()
    clearResults()
    setJsonImport(null)
    setJsonError('')
    setState(out)
    docRef.current = out.document
    setDoc(out.document)
    history.current = new History()
    saver.current?.dispose()
    saver.current = new Autosaver(
      out.revision,
      (d, revision) => (job ? saveJobDraft(job.id, d, revision) : saveMasterCV(d, revision)),
      setSaveState,
    )
    setSaveState('saved')
    // The committed version's content, so the apply-difference warning
    // compares the draft with what applying would use, not with the
    // autosave state.
    const token = ++committedToken.current
    setCommitted(null)
    setCommittedUnknown(false)
    if (job && out.current_version > 0) {
      getVersion(job.id, out.current_version)
        .then(v => {
          if (committedToken.current === token) {
            setCommitted({ version: out.current_version, document: v.document })
          }
        })
        .catch(() => {
          if (committedToken.current === token) setCommittedUnknown(true)
        })
    }
  }

  useEffect(() => {
    if (source) load(source).catch(e => {
      if (source === 'current') {
        setSource(null)
        toast.error(t('Could not load the current CV. Retry or choose another starting point.'))
      } else {
        toast.error(err(e))
      }
    })
    return () => saver.current?.dispose()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [source])

  useEffect(() => {
    const warn = (e: BeforeUnloadEvent) => {
      if (saveState !== 'saved') e.preventDefault()
    }
    window.addEventListener('beforeunload', warn)
    return () => window.removeEventListener('beforeunload', warn)
  }, [saveState])

  const versions = useQuery({
    queryKey: ['cv-versions', job?.id],
    queryFn: () => listVersions(job!.id),
    enabled: !!job && !!state,
  })

  const applyDoc = (next: CVDocument) => {
    clearResults()
    docRef.current = next
    setDoc(next)
    saver.current?.edit(next)
    force(n => n + 1)
  }
  const edit = (next: CVDocument) => {
    if (!doc) return
    history.current.push(doc)
    applyDoc(next)
  }
  const patch = (fn: (d: CVDocument) => CVDocument) => doc && edit(fn(structuredClone(doc)))

  // AI Tailor CV: flush autosave first and bind to the acknowledged
  // revision; edits during the flush stop the preview for re-review.
  const ensureSavedForAI = async (): Promise<{ document: CVDocument; revision: number } | null> => {
    const saverNow = saver.current
    if (!docRef.current || !saverNow) return null
    if (saverNow.state === 'conflict') {
      toast.error(t('This CV was changed in another tab or by your AI. Reload to see the saved copy, or download yours first.'))
      return null
    }
    const genAtStart = contentGen.current
    // Flush only genuinely pending edits. A clean document (including
    // an untouched seed at revision 0) must not be written by preview:
    // no PUT, no revision bump, no draft created on cancel.
    if (saverNow.state === 'saved') {
      return { document: docRef.current, revision: saverNow.revision }
    }
    const stateNow = () => saverNow.state
    let ok = await saverNow.flush()
    while (ok && stateNow() !== 'saved') ok = await saverNow.flush()
    if (!ok || stateNow() !== 'saved') {
      toast.error(t('Save the draft first, then request suggestions.'))
      return null
    }
    if (contentGen.current !== genAtStart || !docRef.current) {
      toast.error(t('The CV changed while saving. Review the new content, then request suggestions again.'))
      return null
    }
    return { document: docRef.current, revision: saverNow.revision }
  }

  // Apply selected AI suggestions as one edit: one undo restores the
  // whole previous document. Stale targets reject the batch intact.
  const applyAISelected = (selected: ReviewSuggestion[], expectedGen: number): boolean => {
    if (contentGen.current !== expectedGen || closing.current) return false
    if (!docRef.current || savingVersion.current) return false
    try {
      edit(applyAssistSuggestions(docRef.current, selected))
      return true
    } catch {
      return false
    }
  }

  // The one way out, for the x button, Escape, outside clicks and the
  // footer Close button alike: wait for the save to land, and only if it
  // cannot (offline, or a conflict with another copy) offer keep-editing /
  // local JSON download / discard. Never drops unsaved edits silently.
  const tryClose = async () => {
    if (closing.current) return
    const saverNow = saver.current
    if (!doc || !saverNow || saverNow.state === 'saved') {
      close()
      return
    }
    closing.current = true
    try {
      const stateNow = () => saverNow.state
      while (saver.current === saverNow &&
        (stateNow() === 'unsaved' || stateNow() === 'saving' || stateNow() === 'error')) {
        const ok = await saverNow.flush()
        if (ok && stateNow() === 'saved') {
          close()
          return
        }
        if (stateNow() === 'error' || stateNow() === 'conflict') break
        // Otherwise an edit landed during the flush; flush that too.
      }
      // A reload may have replaced the saver mid-flush; then judge by the
      // new one instead of spinning on the disposed one.
      const current = saver.current
      if (current && current !== saverNow && current.state === 'saved') close()
      else if (current === saverNow && stateNow() === 'saved') close()
      else setClosePrompt(true)
    } finally {
      closing.current = false
    }
  }
  const tryCloseRef = useRef(tryClose)
  useEffect(() => { tryCloseRef.current = tryClose })
  useEffect(() => {
    registerClose(() => void tryCloseRef.current())
    return () => registerClose(null)
  }, [registerClose])

  const showExactPDF = async () => {
    if (!doc) return
    const gen = contentGen.current
    try {
      const blob = await previewPDF(doc)
      if (contentGen.current !== gen) return // edited since; stale result
      if (pdfUrlRef.current) URL.revokeObjectURL(pdfUrlRef.current)
      const url = URL.createObjectURL(blob)
      pdfUrlRef.current = url
      setPdfUrl(url)
      setPane('preview')
    } catch (e) {
      if (contentGen.current === gen) toast.error(err(e))
    }
  }

  const saveVersion = async () => {
    const saverNow = saver.current
    if (!job || !state || !doc || !saverNow || savingVersion.current) return
    savingVersion.current = true
    try {
      await saveVersionNow(job, state, doc, saverNow)
    } finally {
      savingVersion.current = false
    }
  }
  const saveVersionNow = async (
    job: Job, state: CVDocState, doc: CVDocument, saverNow: Autosaver,
  ) => {
    if (saverNow.state === 'conflict') {
      toast.error(t('This CV was changed in another tab or by your AI. Reload to see the saved copy, or download yours first.'))
      return
    }
    // Save version is bound to the content at click time. Any change
    // while the draft flushes — typing, undo/redo, restore, import —
    // bumps the content generation and cancels the commit: the newest
    // edits stay autosaved as a draft for re-review, and are never
    // silently frozen into a version chosen for older content.
    const genAtClick = contentGen.current
    saverNow.edit(doc)
    // Flush first, then commit exactly the draft revision the server last
    // acknowledged, so a newer draft from another tab cannot be committed
    // in place of the one reviewed here.
    let ok = await saverNow.flush()
    while (ok && saverNow.state !== 'saved') ok = await saverNow.flush()
    if (!ok || saverNow.state !== 'saved') {
      toast.error(t('Save the draft first, then save a version.'))
      return
    }
    if (contentGen.current !== genAtClick) {
      toast.error(t('The CV changed while saving, so no version was saved. Your newest edits are kept as a draft — review them and save a version again.'))
      return
    }
    const draftRevision = saverNow.revision
    try {
      const out = await commitDraft(job.id, state.current_version, requestId.current, draftRevision)
      requestId.current = newId('commit')
      committedToken.current += 1
      // Judge what is committed from the server's snapshot, never from
      // the editor: on a retry after a lost response this request froze
      // older content, and someone else may have committed a newer
      // version since. Compare against the current version's snapshot.
      const currentVersion = out.current_version || out.version
      let committedDoc: CVDocument | null = out.document ?? null
      let unknown = !committedDoc
      if (currentVersion !== out.version) {
        try {
          committedDoc = (await getVersion(job.id, currentVersion)).document
          unknown = false
        } catch {
          committedDoc = null
          unknown = true
        }
      }
      if (committedDoc && !unknown) {
        setCommitted({ version: currentVersion, document: committedDoc })
        setCommittedUnknown(false)
      } else {
        // Never claim the draft matches a snapshot we could not read.
        setCommitted(null)
        setCommittedUnknown(true)
      }
      setState(s => (s ? { ...s, current_version: currentVersion, base_version: currentVersion } : s))
      jobChanged(qc, job.id)
      void qc.invalidateQueries({ queryKey: ['cv-versions', job.id] })
      const latest = docRef.current ?? doc
      const differs = unknown || !committedDoc || !sameDocument(committedDoc, latest)
      if (unknown) {
        toast.error(t('Version {n} saved, but its content could not be confirmed. Review the committed version before applying.', { n: out.version }))
      } else if (out.replayed && currentVersion !== out.version && differs) {
        toast.success(t('Version {n} was already saved, and version {m} is now current. Your newest edits are still a draft — save a new version when you are ready.', { n: out.version, m: currentVersion }))
      } else if (out.replayed && differs) {
        toast.success(t('Version {n} was already saved. Your newest edits are still a draft — save a new version when you are ready.', { n: out.version }))
      } else if (out.replayed && currentVersion !== out.version) {
        toast.success(t('Version {n} was already saved, and version {m} is now current.', { n: out.version, m: currentVersion }))
      } else if (out.replayed) {
        toast.success(t('Version {n} was already saved.', { n: out.version }))
      } else if (differs) {
        toast.success(t('Version {n} saved. Your newest edits are still a draft — save a new version when you are ready.', { n: out.version }))
      } else {
        toast.success(t('Version {n} saved.', { n: out.version }))
      }
    } catch (e) {
      if (e instanceof ApiError && e.status === 409) {
        // The draft moved on elsewhere; keep this draft as it is.
        requestId.current = newId('commit')
        toast.error(t('This draft changed elsewhere before the version was saved. Your draft is kept — review it and save a version again.'))
      } else {
        toast.error(err(e))
      }
      void versions.refetch()
    }
  }

  // Re-import a JSON file this editor exported. The server checks the
  // schema; a wrong file leaves the current document untouched, and a good
  // one is only previewed until the user confirms the replacement.
  const importJSONFile = async (file: File) => {
    try {
      const out = await importJSON(await file.text())
      setJsonError('')
      setJsonImport({ document: out.document, fileName: file.name })
    } catch (e) {
      setJsonImport(null)
      setJsonError(
        e instanceof ApiError && e.status === 400
          ? t('That file is not a valid CV JSON file. Your current CV is unchanged.')
          : err(e),
      )
    }
  }

  const restore = async (version: number) => {
    if (!job) return
    try {
      const out = await getVersion(job.id, version)
      edit(out.document)
      toast.success(t('Version {n} restored into the draft. History is unchanged.', { n: version }))
    } catch (e) {
      toast.error(err(e))
    }
  }

  const preview = useMemo(() => (doc ? previewHTML(doc) : ''), [doc])

  if (job && !source) {
    return (
      <>
        <Body>
          <p>{t('Start this job copy from:')}</p>
          <div className="flex flex-wrap gap-2">
            <Button className="h-11" onClick={() => setSource('master')}>{t('My master CV')}</Button>
            <Button variant="outline" className="h-11" onClick={() => setSource('current')}>{t('Current version')}</Button>
            <Button variant="outline" className="h-11" onClick={() => setSource('blank')}>{t('Blank')}</Button>
          </div>
          <p className="text-muted-foreground">
            {t('Editing this copy never changes your master CV or other jobs.')}
          </p>
        </Body>
        <Footer>
          <Button variant="outline" className="h-11" onClick={tryClose}>{t('Close')}</Button>
        </Footer>
      </>
    )
  }
  if (!doc || !state) {
    return (
      <Body><Loading /></Body>
    )
  }

  const saveLabel =
    saveState === 'saving' ? t('Saving…')
    : saveState === 'saved' ? t('Saved')
    : saveState === 'unsaved' ? t('Unsaved changes')
    : saveState === 'conflict' ? t('Changed elsewhere')
    : t("Couldn't save")
  const pages = estimatePages(doc)
  // Based on the committed version's content versus the current draft, so
  // it stays (or clears) correctly whatever the autosave state is.
  const draftDiffers = !!job && state.current_version > 0 &&
    (committedUnknown ||
      (committed !== null &&
        (committed.version !== state.current_version || !sameDocument(committed.document, doc))))
  const jsonSections = jsonImport?.document.sections ?? []
  const jsonItems = jsonSections.reduce((n, sec) => n + sec.items.length, 0)
  const jsonHiddenSections = jsonSections.filter(sec => !sec.visible).length
  const jsonHiddenItems = jsonSections.reduce(
    (n, sec) => n + sec.items.filter(i => !i.visible).length, 0)

  return (
    <>
      <Body>
        <div className="flex flex-wrap items-center gap-2">
          <span aria-live="polite" className="text-muted-foreground">{saveLabel}</span>
          {saveState === 'error' && (
            <Button variant="outline" className="h-10" onClick={() => saver.current?.retry()}>{t('Retry')}</Button>
          )}
          <span className="flex-1" />
          <Button variant="ghost" size="icon" aria-label={t('Undo')} disabled={!history.current.canUndo}
            onClick={() => { const d = history.current.undo(doc); if (d) applyDoc(d) }}>
            <Undo2 />
          </Button>
          <Button variant="ghost" size="icon" aria-label={t('Redo')} disabled={!history.current.canRedo}
            onClick={() => { const d = history.current.redo(doc); if (d) applyDoc(d) }}>
            <Redo2 />
          </Button>
          <Button variant={pane === 'edit' ? 'default' : 'outline'} className="h-10" onClick={() => setPane('edit')}>
            {t('Edit')}
          </Button>
          <Button variant={pane === 'preview' ? 'default' : 'outline'} className="h-10" onClick={() => setPane('preview')}>
            <Eye />{t('Preview')}
          </Button>
        </div>

        {saveState === 'conflict' && (
          <Problem>
            {t('This CV was changed in another tab or by your AI. Reload to see the saved copy, or download yours first.')}
            <span className="flex flex-wrap gap-2 pt-2">
              <Button variant="outline" className="h-10" onClick={() => source && load(source).catch(e => toast.error(err(e)))}>
                {t('Reload saved copy')}
              </Button>
              <Button variant="outline" className="h-10"
                onClick={() => saveBlob(localJSONBlob(doc), 'cv-local-copy.json')}>
                {t('Download my copy')}
              </Button>
            </span>
          </Problem>
        )}
        {draftDiffers && (
          <Problem>{t('The draft differs from the committed version used for applying. Review the committed PDF or save a new version first.')}</Problem>
        )}
        {pages > 2 && <Problem>{t('This looks like about {n} pages. Consider trimming it.', { n: pages })}</Problem>}

        <div className="mt-4">
          <CVAssistPanel
            jobId={job?.id}
            source={job ? (state.exists ? 'job_draft' : (source ?? 'master')) : 'master'}
            contentGen={contentGen.current}
            ensureSaved={ensureSavedForAI}
            onApplySelected={applyAISelected}
            externalRequest={aiRequest}
          />
        </div>

        <div className="grid gap-5 lg:grid-cols-2">
          <div className={pane === 'preview' ? 'hidden lg:block' : ''}>
            <BasicsForm doc={doc} patch={patch} />
            {doc.sections.map((s, si) => (
              <section key={s.id} className="mt-5 space-y-3 rounded-xl border p-4">
                <div className="flex flex-wrap items-center gap-2">
                  <Input
                    value={s.title}
                    aria-label={t('Section title')}
                    className="min-w-40 flex-1"
                    onChange={e => patch(d => { d.sections[si].title = e.target.value; return d })}
                  />
                  <Button variant="ghost" size="icon" aria-label={t('Move section up')} disabled={si === 0}
                    onClick={() => patch(d => { d.sections = move(d.sections, si, -1); return d })}><ArrowUp /></Button>
                  <Button variant="ghost" size="icon" aria-label={t('Move section down')} disabled={si === doc.sections.length - 1}
                    onClick={() => patch(d => { d.sections = move(d.sections, si, 1); return d })}><ArrowDown /></Button>
                  <Button variant="ghost" size="icon" aria-label={s.visible ? t('Hide section') : t('Show section')}
                    onClick={() => patch(d => { d.sections[si].visible = !d.sections[si].visible; return d })}>
                    {s.visible ? <Eye /> : <EyeOff />}
                  </Button>
                  <Button variant="ghost" size="icon" aria-label={t('Remove section')}
                    onClick={() => patch(d => { d.sections.splice(si, 1); return d })}><Trash2 /></Button>
                </div>
                {s.items.map((it, ii) => (
                  <div key={it.id} className="space-y-2 rounded-lg bg-muted/40 p-3">
                    <div className="grid gap-2 sm:grid-cols-2">
                      <Field label={t('Title')} value={it.title}
                        onChange={v => patch(d => { d.sections[si].items[ii].title = v; return d })} />
                      <Field label={t('Organisation')} value={it.subtitle}
                        onChange={v => patch(d => { d.sections[si].items[ii].subtitle = v; return d })} />
                      <Field label={t('Start')} value={it.start}
                        onChange={v => patch(d => { d.sections[si].items[ii].start = v; return d })} />
                      <Field label={t('End')} value={it.end}
                        onChange={v => patch(d => { d.sections[si].items[ii].end = v; return d })} />
                      <Field label={t('Location')} value={it.location}
                        onChange={v => patch(d => { d.sections[si].items[ii].location = v; return d })} />
                      <Field label={t('Link')} value={it.url}
                        onChange={v => patch(d => { d.sections[si].items[ii].url = v; return d })} />
                    </div>
                    <label className="flex items-center gap-2">
                      <Checkbox checked={it.current}
                        onCheckedChange={v => patch(d => { d.sections[si].items[ii].current = v === true; return d })} />
                      {t('Current position')}
                    </label>
                    <label className="block space-y-1">
                      <span className="text-small text-muted-foreground">{t('Summary')}</span>
                      <Textarea value={it.summary} className="min-h-16"
                        onChange={e => patch(d => { d.sections[si].items[ii].summary = e.target.value; return d })} />
                    </label>
                    <label className="block space-y-1">
                      <span className="text-small text-muted-foreground">{t('Bullets, one per line')}</span>
                      <Textarea value={it.bullets.join('\n')} className="min-h-20"
                        onChange={e => patch(d => { d.sections[si].items[ii].bullets = e.target.value.split('\n'); return d })} />
                    </label>
                    {s.visible && it.visible && it.bullets.some(b => b.trim() !== '') && (
                      <div className="flex flex-wrap gap-1">
                        {it.bullets.map((b, bi) => b.trim() === '' ? null : (
                          <Button key={bi} variant="ghost" className="h-9"
                            aria-label={`${t('Improve bullet')} ${bi + 1}`}
                            onClick={async () => {
                              setAiRequest({
                                action: 'improve_bullet',
                                nonce: Date.now(),
                                bulletTarget: {
                                  target_ref: 'T1', kind: 'bullet',
                                  section_id: s.id, item_id: it.id, bullet_index: bi,
                                  original_fingerprint: await fingerprint(b),
                                },
                              })
                            }}>
                            {t('Improve bullet')} {bi + 1}
                          </Button>
                        ))}
                      </div>
                    )}
                    <div className="flex flex-wrap gap-1">
                      <Button variant="ghost" size="icon" aria-label={t('Move item up')} disabled={ii === 0}
                        onClick={() => patch(d => { d.sections[si].items = move(d.sections[si].items, ii, -1); return d })}><ArrowUp /></Button>
                      <Button variant="ghost" size="icon" aria-label={t('Move item down')} disabled={ii === s.items.length - 1}
                        onClick={() => patch(d => { d.sections[si].items = move(d.sections[si].items, ii, 1); return d })}><ArrowDown /></Button>
                      <Button variant="ghost" size="icon" aria-label={it.visible ? t('Hide item') : t('Show item')}
                        onClick={() => patch(d => { d.sections[si].items[ii].visible = !d.sections[si].items[ii].visible; return d })}>
                        {it.visible ? <Eye /> : <EyeOff />}
                      </Button>
                      <Button variant="ghost" size="icon" aria-label={t('Remove item')}
                        onClick={() => patch(d => { d.sections[si].items.splice(ii, 1); return d })}><Trash2 /></Button>
                    </div>
                  </div>
                ))}
                <Button variant="outline" className="h-10"
                  onClick={() => patch(d => { d.sections[si].items.push(blankItem()); return d })}>
                  <Plus />{t('Add item')}
                </Button>
              </section>
            ))}
            <div className="mt-4 flex flex-wrap gap-2">
              {SECTION_TYPES.map(type => (
                <Button key={type} variant="outline" className="h-10"
                  onClick={() => patch(d => { d.sections.push(blankSection(type, sectionTitleKey(t, type))); return d })}>
                  <Plus />{sectionTitleKey(t, type)}
                </Button>
              ))}
            </div>
            <PresentationForm doc={doc} patch={patch} />
            <div className="mt-5 space-y-2">
              <div className="flex flex-wrap gap-2">
                <Button variant="outline" className="h-10" onClick={() => setImportOpen(o => !o)}>
                  <Upload />{t('Start from existing CV text')}
                </Button>
                <Button variant="outline" className="h-10" onClick={async () => {
                  try {
                    const out = await importUploaded()
                    edit(out.document)
                    toast.success(t('Imported from your uploaded CV — review it before saving a version.'))
                  } catch (e) { toast.error(err(e)) }
                }}>
                  <Upload />{t('Import from uploaded CV')}
                </Button>
                <Button variant="outline" className="h-10" onClick={() => jsonFile.current?.click()}>
                  <Upload />{t('Import JSON file')}
                </Button>
                <input ref={jsonFile} type="file" accept=".json,application/json" className="hidden"
                  aria-label={t('Choose a CV JSON file')}
                  onChange={e => {
                    const f = e.target.files?.[0]
                    e.target.value = ''
                    if (f) void importJSONFile(f)
                  }} />
              </div>
              {importOpen && (
                <div className="space-y-2">
                  <Textarea value={importValue} className="min-h-32" aria-label={t('Paste your CV text')}
                    placeholder={t('Paste your CV text')} onChange={e => setImportValue(e.target.value)} />
                  <p className="text-muted-foreground">
                    {t('Review the result before saving a version. Anything unclassified is kept, and nothing is invented.')}
                  </p>
                  <Button className="h-10" onClick={async () => {
                    try {
                      const out = await importText(importValue)
                      edit(out.document)
                      setImportOpen(false)
                    } catch (e) { toast.error(err(e)) }
                  }}>{t('Import for review')}</Button>
                </div>
              )}
              {jsonError && <Problem>{jsonError}</Problem>}
              {jsonImport && (
                <div className="space-y-2 rounded-xl border p-4">
                  <h3 className="font-semibold">
                    {t('Review this JSON CV before replacing your current one.')}
                  </h3>
                  <p className="text-muted-foreground">{t('File: {name}', { name: jsonImport.fileName })}</p>
                  <p className="font-semibold">
                    {jsonImport.document.basics.name || t('No name in this file')}
                  </p>
                  {jsonImport.document.basics.headline && (
                    <p className="text-muted-foreground">{jsonImport.document.basics.headline}</p>
                  )}
                  <p>{t('{n} section(s), {m} item(s)', { n: jsonSections.length, m: jsonItems })}</p>
                  {(jsonHiddenSections > 0 || jsonHiddenItems > 0) && (
                    <p>{t('{n} hidden section(s), {m} hidden item(s)',
                      { n: jsonHiddenSections, m: jsonHiddenItems })}</p>
                  )}
                  <p className="text-muted-foreground">
                    {t('Sections: {list}', {
                      list: jsonSections
                        .map(sec => sec.title + (sec.visible ? '' : ` (${t('hidden')})`))
                        .join(' · ') || '—',
                    })}
                  </p>
                  <div className="flex flex-wrap gap-2">
                    <Button className="h-10" onClick={() => {
                      edit(jsonImport.document)
                      setJsonImport(null)
                      toast.success(t('JSON CV imported — review the result.'))
                    }}>
                      {t('Use this CV')}
                    </Button>
                    <Button variant="outline" className="h-10" onClick={() => setJsonImport(null)}>
                      {t('Cancel')}
                    </Button>
                  </div>
                </div>
              )}
            </div>
          </div>

          <div className={pane === 'edit' ? 'hidden lg:block' : ''}>
            <div className="lg:sticky lg:top-0 space-y-3">
              <p className="text-muted-foreground">{t('A4 preview · about {n} page(s)', { n: pages })}</p>
              {pdfUrl ? (
                <iframe title={t('Exact PDF preview')} src={pdfUrl} className="h-160 w-full rounded-xl border bg-white" />
              ) : (
                <iframe title={t('CV preview')} sandbox="" srcDoc={preview} className="h-160 w-full rounded-xl border bg-white" />
              )}
              <div className="flex flex-wrap gap-2">
                <Button variant="outline" className="h-10" onClick={showExactPDF}>
                  <FileText />{t('Exact PDF preview')}
                </Button>
                <Button variant="outline" className="h-10" onClick={async () => {
                  const gen = contentGen.current
                  try {
                    const out = await pdfText(doc)
                    if (contentGen.current === gen) setAtsText(out.text)
                  } catch (e) {
                    if (contentGen.current === gen) toast.error(err(e))
                  }
                }}>
                  <FileText />{t('Text extracted from PDF (ATS check)')}
                </Button>
              </div>
              {atsText !== null && (
                <div className="space-y-1 rounded-xl border p-4">
                  <h3 className="font-semibold">{t('Text extracted from PDF (ATS check)')}</h3>
                  <p className="text-muted-foreground">
                    {t('This is the text read back from the exported PDF, in reading order. It is a check only, with no guarantee of hiring-system acceptance.')}
                  </p>
                  <pre className="max-h-96 overflow-auto whitespace-pre-wrap text-sm">{atsText}</pre>
                </div>
              )}
              {job && (
                <div className="space-y-2 rounded-xl border p-4">
                  <h3 className="font-semibold">{t('Job description')}</h3>
                  <p className="max-h-64 overflow-y-auto whitespace-pre-line text-muted-foreground">
                    {job.jd_full || job.jd_summary || t('No description saved for this job.')}
                  </p>
                  <Button variant="outline" className="h-10" onClick={async () => {
                    const gen = contentGen.current
                    try {
                      const out = await keywordCheck(job.id, doc)
                      if (contentGen.current === gen) setKeywords(out)
                    } catch (e) {
                      if (contentGen.current === gen) toast.error(err(e))
                    }
                  }}>{t('Check keywords')}</Button>
                  {keywords && (
                    <div className="space-y-1">
                      <p>{t('Matching: {list}', { list: keywords.matched.join(', ') || '—' })}</p>
                      <p>{t('Missing: {list}', { list: keywords.missing.join(', ') || '—' })}</p>
                      <p className="text-muted-foreground">
                        {t('These are local text checks only, with no guarantee of hiring-system acceptance.')}
                      </p>
                    </div>
                  )}
                </div>
              )}
              {job && versions.data && versions.data.length > 0 && (
                <div className="space-y-2 rounded-xl border p-4">
                  <h3 className="flex items-center gap-2 font-semibold"><HistoryIcon />{t('Saved versions')}</h3>
                  <p className="text-muted-foreground">{t('{n} of 30 versions used', { n: versions.data.length })}</p>
                  {[...versions.data].reverse().map(v => (
                    <div key={v.version} className="flex flex-wrap items-center gap-2">
                      <span>{t('Version {n}', { n: v.version })}{v.current ? ` · ${t('used for applying')}` : ''}</span>
                      <span className="flex-1" />
                      <Button variant="outline" className="h-10"
                        onClick={() => download(`/jobs/${job.id}/cv/versions/${v.version}/pdf`, `cv-job-${job.id}-v${v.version}.pdf`).catch(e => toast.error(err(e)))}>
                        <Download />{t('PDF')}
                      </Button>
                      <Button variant="outline" className="h-10" onClick={() => restore(v.version)}>{t('Restore to draft')}</Button>
                    </div>
                  ))}
                </div>
              )}
            </div>
          </div>
        </div>
      </Body>
      <Footer>
        <Button variant="outline" className="h-11"
          onClick={() => saveBlob(localJSONBlob(doc), 'cv.json')}>
          <Download />{t('JSON')}
        </Button>
        <Button variant="outline" className="h-11"
          onClick={() => exportDoc(doc, 'markdown').then(b => saveBlob(b, 'cv.md')).catch(e => toast.error(err(e)))}>
          <Download />{t('Markdown')}
        </Button>
        <Button variant="outline" className="h-11" onClick={async () => {
          try { saveBlob(await previewPDF(doc), job ? `cv-job-${job.id}-draft.pdf` : 'cv-master.pdf') }
          catch (e) { toast.error(err(e)) }
        }}>
          <Download />{t('Download PDF')}
        </Button>
        {job && (
          <Button className="h-11" disabled={state.current_version >= 30} onClick={saveVersion}>
            {state.current_version >= 30 ? t('30 versions saved') : t('Save version')}
          </Button>
        )}
        <Button variant="outline" className="h-11" onClick={tryClose}>{t('Close')}</Button>
      </Footer>
      <AlertDialog open={closePrompt} onOpenChange={o => !o && setClosePrompt(false)}>
        <AlertDialogContent className="sm:max-w-md">
          <AlertDialogHeader>
            <AlertDialogTitle>{t('Your changes are not saved yet.')}</AlertDialogTitle>
            <AlertDialogDescription>
              {saveState === 'conflict'
                ? t('This CV was changed elsewhere, so your copy cannot be saved here. Download a local JSON copy, keep editing, or close anyway — the saved draft stays as it is.')
                : t('Saving failed, so your latest changes are only in this window. Download a local JSON copy, keep editing, or close anyway — the last saved draft stays as it is.')}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter className="flex-wrap">
            <AlertDialogCancel className="h-11">{t('Keep editing')}</AlertDialogCancel>
            <Button variant="outline" className="h-11"
              onClick={() => saveBlob(localJSONBlob(doc), 'cv-local-copy.json')}>
              <Download />{t('Download my copy')}
            </Button>
            <AlertDialogAction variant="destructive" className="h-11"
              onClick={() => { setClosePrompt(false); close() }}>
              {t('Close anyway')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )
}

function sectionTitleKey(t: (key: string) => string, type: string): string {
  switch (type) {
    case 'experience': return t('Experience')
    case 'education': return t('Education')
    case 'skills': return t('Skills')
    case 'projects': return t('Projects')
    case 'certifications': return t('Certifications')
    case 'languages': return t('Languages')
    default: return t('Custom section')
  }
}

function Field({ label, value, onChange }: { label: string; value: string; onChange: (v: string) => void }) {
  return (
    <label className="block space-y-1">
      <span className="text-small text-muted-foreground">{label}</span>
      <Input value={value} onChange={e => onChange(e.target.value)} />
    </label>
  )
}

function BasicsForm({ doc, patch }: { doc: CVDocument; patch: (fn: (d: CVDocument) => CVDocument) => void }) {
  const { t } = useTranslation()
  const b = doc.basics
  const set = (key: keyof CVDocument['basics']) => (v: string) =>
    patch(d => { d.basics[key] = v; return d })
  return (
    <section className="space-y-3 rounded-xl border p-4">
      <h3 className="font-semibold">{t('Contact details')}</h3>
      <div className="grid gap-2 sm:grid-cols-2">
        <Field label={t('Full name')} value={b.name} onChange={set('name')} />
        <Field label={t('Headline')} value={b.headline} onChange={set('headline')} />
        <Field label={t('Email')} value={b.email} onChange={set('email')} />
        <Field label={t('Phone')} value={b.phone} onChange={set('phone')} />
        <Field label={t('Location')} value={b.location} onChange={set('location')} />
        <Field label={t('Website')} value={b.website} onChange={set('website')} />
      </div>
      <label className="block space-y-1">
        <span className="text-small text-muted-foreground">{t('Summary')}</span>
        <Textarea value={b.summary} className="min-h-20" onChange={e => set('summary')(e.target.value)} />
      </label>
    </section>
  )
}

function PresentationForm({ doc, patch }: { doc: CVDocument; patch: (fn: (d: CVDocument) => CVDocument) => void }) {
  const { t } = useTranslation()
  const p = doc.presentation
  const select = 'h-11 rounded-lg border bg-background px-3'
  return (
    <section className="mt-5 space-y-3 rounded-xl border p-4">
      <h3 className="font-semibold">{t('Template and style')}</h3>
      <div className="grid gap-2 sm:grid-cols-2">
        <label className="block space-y-1">
          <span className="text-small text-muted-foreground">{t('Template')}</span>
          <select className={select} value={p.template} aria-label={t('Template')}
            onChange={e => patch(d => { d.presentation.template = e.target.value; return d })}>
            <option value="classic">{t('Classic single column')}</option>
            <option value="compact">{t('Compact')}</option>
            <option value="columns">{t('Two columns')}</option>
          </select>
        </label>
        <label className="block space-y-1">
          <span className="text-small text-muted-foreground">{t('Font')}</span>
          <select className={select} value={p.font} aria-label={t('Font')}
            onChange={e => patch(d => { d.presentation.font = e.target.value; return d })}>
            <option value="sans">{t('Sans')}</option>
            <option value="serif">{t('Serif')}</option>
            <option value="mono">{t('Monospace')}</option>
          </select>
        </label>
        <label className="block space-y-1">
          <span className="text-small text-muted-foreground">{t('Accent colour')}</span>
          <Input type="color" value={p.accent} aria-label={t('Accent colour')}
            onChange={e => patch(d => { d.presentation.accent = e.target.value; return d })} />
        </label>
      </div>
      {([
        ['font_size', t('Font size'), 9, 13, 0.5],
        ['spacing', t('Line spacing'), 1.1, 1.8, 0.05],
        ['margin', t('Margin (mm)'), 10, 25, 1],
      ] as const).map(([key, label, min, max, step]) => (
        <label key={key} className="block space-y-1">
          <span className="text-small text-muted-foreground">{label}: {p[key]}</span>
          <input type="range" min={min} max={max} step={step} value={p[key]} aria-label={label} className="w-full"
            onChange={e => patch(d => { d.presentation[key] = Number(e.target.value); return d })} />
        </label>
      ))}
    </section>
  )
}

