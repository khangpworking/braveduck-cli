// The structured CV editor: master CV and per-job tailored copies.
// Drafts autosave with revision checking; only "Save version" freezes a
// job version. The exact PDF preview is rendered by the server.
import { useEffect, useMemo, useRef, useState } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import {
  ArrowDown, ArrowUp, Download, Eye, EyeOff, FileText, History as HistoryIcon,
  Plus, Redo2, Trash2, Undo2, Upload,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { jobChanged, type Job } from '@/lib/api'
import {
  Autosaver, History, blankItem, blankSection, commitDraft, estimatePages, exportDoc,
  getJobDraft, getMasterCV, getVersion, importText, importUploaded, keywordCheck, listVersions, move, pdfText,
  newId, previewHTML, previewPDF, saveBlob, saveJobDraft, saveMasterCV,
  type CVDocState, type CVDocument, type SaveState,
} from '@/lib/cvBuilder'
import { download } from '@/lib/settings'
import { Button } from '@/components/ui/button'
import { Checkbox } from '@/components/ui/checkbox'
import { Input } from '@/components/ui/input'
import { Textarea } from '@/components/ui/textarea'
import { confirm } from '@/components/settings/Confirm'
import { Body, Footer, Loading, Problem, Win, useErr } from '@/components/settings/parts'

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
  return (
    <Win open={p.open} onOpenChange={p.onOpenChange} title={title} full>
      {p.open && <EditorBody job={p.job} close={() => p.onOpenChange(false)} />}
    </Win>
  )
}

function EditorBody({ job, close }: { job?: Job; close: () => void }) {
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
  const history = useRef(new History())
  const saver = useRef<Autosaver | null>(null)
  const requestId = useRef(newId('commit'))
  const [, force] = useState(0)

  const load = async (src: string) => {
    const out = job ? await getJobDraft(job.id, src) : await getMasterCV()
    setState(out)
    setDoc(out.document)
    history.current = new History()
    saver.current?.dispose()
    saver.current = new Autosaver(
      out.revision,
      (d, revision) => (job ? saveJobDraft(job.id, d, revision) : saveMasterCV(d, revision)),
      setSaveState,
    )
    setSaveState('saved')
  }

  useEffect(() => {
    if (source) load(source).catch(e => toast.error(err(e)))
    return () => saver.current?.dispose()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [source])

  useEffect(() => {
    const warn = (e: BeforeUnloadEvent) => {
      if (saveState === 'unsaved' || saveState === 'saving' || saveState === 'error') e.preventDefault()
    }
    window.addEventListener('beforeunload', warn)
    return () => window.removeEventListener('beforeunload', warn)
  }, [saveState])

  const versions = useQuery({
    queryKey: ['cv-versions', job?.id],
    queryFn: () => listVersions(job!.id),
    enabled: !!job && !!state,
  })

  const edit = (next: CVDocument) => {
    if (!doc) return
    history.current.push(doc)
    setDoc(next)
    saver.current?.edit(next)
    force(n => n + 1)
  }
  const patch = (fn: (d: CVDocument) => CVDocument) => doc && edit(fn(structuredClone(doc)))

  const tryClose = async () => {
    if (saveState === 'unsaved' || saveState === 'saving') {
      const ok = await saver.current?.flush()
      if (!ok) {
        const yes = await confirm({
          title: t('Your changes are not saved yet.'),
          body: t('Close anyway? The last saved draft stays as it is.'),
          ok: t('Close anyway'),
          danger: true,
        })
        if (!yes) return
      }
    }
    if (saveState === 'conflict' || saveState === 'error') {
      const yes = await confirm({
        title: t('Your changes are not saved yet.'),
        body: t('Close anyway? The last saved draft stays as it is.'),
        ok: t('Close anyway'),
        danger: true,
      })
      if (!yes) return
    }
    close()
  }

  const showExactPDF = async () => {
    if (!doc) return
    try {
      const blob = await previewPDF(doc)
      if (pdfUrl) URL.revokeObjectURL(pdfUrl)
      setPdfUrl(URL.createObjectURL(blob))
      setPane('preview')
    } catch (e) {
      toast.error(err(e))
    }
  }

  const saveVersion = async () => {
    if (!job || !state || !doc) return
    saver.current?.edit(doc)
    if (!(await saver.current?.flush())) {
      toast.error(t('Save the draft first, then save a version.'))
      return
    }
    try {
      const out = await commitDraft(job.id, state.current_version, requestId.current)
      requestId.current = newId('commit')
      setState(s => (s ? { ...s, current_version: out.version, base_version: out.version } : s))
      jobChanged(qc, job.id)
      void qc.invalidateQueries({ queryKey: ['cv-versions', job.id] })
      toast.success(t('Version {n} saved.', { n: out.version }))
    } catch (e) {
      toast.error(err(e))
      void versions.refetch()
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
          <Button variant="outline" className="h-11" onClick={close}>{t('Close')}</Button>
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
  const draftDiffers = !!job && state.current_version > 0 && saveState !== 'saved'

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
            onClick={() => { const d = history.current.undo(doc); if (d) { setDoc(d); saver.current?.edit(d); force(n => n + 1) } }}>
            <Undo2 />
          </Button>
          <Button variant="ghost" size="icon" aria-label={t('Redo')} disabled={!history.current.canRedo}
            onClick={() => { const d = history.current.redo(doc); if (d) { setDoc(d); saver.current?.edit(d); force(n => n + 1) } }}>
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
                onClick={() => exportDoc(doc, 'json').then(b => saveBlob(b, 'cv-local-copy.json')).catch(e => toast.error(err(e)))}>
                {t('Download my copy')}
              </Button>
            </span>
          </Problem>
        )}
        {draftDiffers && (
          <Problem>{t('The draft differs from the committed version used for applying. Review the committed PDF or save a new version first.')}</Problem>
        )}
        {pages > 2 && <Problem>{t('This looks like about {n} pages. Consider trimming it.', { n: pages })}</Problem>}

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
                  try { setAtsText((await pdfText(doc)).text) } catch (e) { toast.error(err(e)) }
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
                    try { setKeywords(await keywordCheck(job.id, doc)) } catch (e) { toast.error(err(e)) }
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
          onClick={() => exportDoc(doc, 'json').then(b => saveBlob(b, 'cv.json')).catch(e => toast.error(err(e)))}>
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

