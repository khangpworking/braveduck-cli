import { useEffect, useReducer, useRef, useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { ApiError, addContent } from '@/lib/api'
import { stageName } from '@/lib/jobs'
import { addLands, addProblem, detect, noProblem } from '@/lib/addJob'
import { serverError } from '@/lib/serverText'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Textarea } from '@/components/ui/textarea'
import type { DuplicateMatch } from '@/lib/gen/api'

export function AddJob({ open, onOpenChange, onAdded }: {
  open: boolean
  onOpenChange: (o: boolean) => void
  onAdded: (id: number) => void
}) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const [v, setV] = useState('')
  const [{ dups, err }, problem] = useReducer(addProblem, noProblem)
  // Each opening has a number; showing is the one on screen (null: closed).
  const openings = useRef(0)
  const showing = useRef<number | null>(null)
  useEffect(() => {
    if (open) {
      showing.current = ++openings.current
      setV('')
      problem({ type: 'clear' })
    } else {
      showing.current = null
    }
  }, [open])
  const add = useMutation({
    mutationFn: ({ text }: { text: string; opening: number }) => addContent(text),
    onSuccess: (res, { opening }) => {
      void qc.invalidateQueries()
      // Closed while reading (or opened again since): announce it, but
      // leave the dialog and the selection where the user is now.
      const lands = addLands(opening, showing.current)
      if (lands) onOpenChange(false)
      if ('group' in res) {
        toast(res.added ? t('Group added. braveduck looks for new jobs in it every day.') : t('You already follow this group.'))
        return
      }
      if (lands) {
        toast(t('Added to Saved'))
        onAdded(res.id)
      } else {
        toast(t('Added to Saved'), { action: { label: t('Open'), onClick: () => onAdded(res.id) } })
      }
    },
    onError: (e: Error) => {
      if (e instanceof ApiError && e.status === 409 && Array.isArray(e.body.duplicates)) {
        problem({ type: 'duplicate', dups: e.body.duplicates as DuplicateMatch[] })
      } else {
        problem({ type: 'failed', err: serverError(e.message, t) })
      }
    },
  })
  const d = detect(v)
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>{t('Add a job')}</DialogTitle>
          <DialogDescription>{t('Paste a link, a Facebook group, or the text of a posting.')}</DialogDescription>
        </DialogHeader>
        <Textarea
          value={v}
          onChange={e => {
            setV(e.target.value)
            problem({ type: 'clear' })
          }}
          placeholder={t('Paste here')}
          aria-label={t('Link or text of the posting')}
          className="min-h-32"
          autoFocus
        />
        <p className="min-h-6 font-medium" role="status">
          {d && t(d.msg)}
        </p>
        {dups.length > 0 && (
          <div className="rounded-lg border border-warning-border bg-warning-muted p-3" role="alert">
            <p className="font-semibold">{t('This job is already on your board:')}</p>
            {dups.map(x => (
              <button
                type="button"
                key={x.id}
                className="block py-1 text-left font-medium text-primary underline-offset-4 hover:underline"
                onClick={() => {
                  onOpenChange(false)
                  onAdded(x.id)
                }}
              >
                {x.title} · {t(stageName(x.status))}
              </button>
            ))}
          </div>
        )}
        {err && (
          <p className="text-danger" role="alert">
            {err}
          </p>
        )}
        <Button className="h-12" disabled={!d?.ok || add.isPending} onClick={() => add.mutate({ text: v.trim(), opening: openings.current })}>
          {add.isPending ? t('Reading the posting…') : t('Add')}
        </Button>
      </DialogContent>
    </Dialog>
  )
}
