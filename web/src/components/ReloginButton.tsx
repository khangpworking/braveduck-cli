// "Log in again" for a saved login already known to be expired, shown
// where the user is (job detail, board source warning) instead of only in
// an error toast. The login window opens on the owner's computer
// (R-SES08), so the action stays hidden until setup resolves and for
// hosted non-owners. Nothing starts until the user clicks; logging in
// never applies or syncs by itself.
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { Q, S, hostedOf } from '@/lib/settings'
import { Button } from '@/components/ui/button'

export function ReloginButton({ platformId, size }: { platformId: string; size?: 'xl' }) {
  const { t } = useTranslation()
  const qc = useQueryClient()
  const setup = useQuery({ queryKey: Q.setup, queryFn: S.setup })
  const hosted = hostedOf(setup.data)
  const connect = useMutation({
    mutationFn: S.connect,
    onSuccess: () => toast(t('A browser window opened — log in there.')),
    onError: (e: Error) => toast.error(t("Couldn't start login: {error}", { error: e.message })),
    onSettled: () => {
      for (const k of [Q.platforms, Q.setup]) void qc.invalidateQueries({ queryKey: k })
    },
  })
  if (!setup.data || (hosted && !hosted.owner)) return null
  return (
    <Button
      variant="outline"
      size={size}
      className={size ? undefined : 'h-10'}
      disabled={connect.isPending}
      onClick={() => connect.mutate(platformId)}
    >
      {t('Log in again')}
    </Button>
  )
}
