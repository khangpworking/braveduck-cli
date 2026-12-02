import { useEffect, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'
import type { Job } from '@/lib/api'
import { canSaveDetails, fillDetails, noDetails, type Details } from '@/lib/jobEdit'
import { Button } from '@/components/ui/button'
import { Dialog, DialogContent, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog'
import { Input } from '@/components/ui/input'
import type { JobActions } from './useJobActions'

export function EditDetails({ job, a, open, onOpenChange }: { job: Job; a: JobActions; open: boolean; onOpenChange: (o: boolean) => void }) {
  const { t } = useTranslation()
  const [v, setV] = useState<Details>(noDetails)
  // Filled as it opens; a board refresh while it's open keeps what's typed.
  const wasOpen = useRef(false)
  useEffect(() => {
    setV(cur => fillDetails(wasOpen.current, open, job, cur))
    wasOpen.current = open
  }, [open, job])
  const field = (k: keyof Details, label: string) => (
    <label className="grid gap-1 text-sm font-medium">
      {label}
      <Input value={v[k]} onChange={e => setV({ ...v, [k]: e.target.value })} className="h-11" />
    </label>
  )
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>{t('Edit details')}</DialogTitle>
        </DialogHeader>
        <div className="grid gap-3">
          {field('title', t('Title'))}
          {field('company', t('Company'))}
          {field('salary', t('Pay'))}
          {field('location', t('Where'))}
        </div>
        <DialogFooter>
          <Button
            className="h-11"
            disabled={!canSaveDetails(v, a.edit.isPending)}
            onClick={() => a.edit.mutate(v, { onSuccess: () => onOpenChange(false) })}
          >
            {t('Save')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
