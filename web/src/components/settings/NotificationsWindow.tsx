// Outbound daily notification settings: master schedule/filter and the 5
// delivery channels (ntfy, email, custom webhook, Zalo, Telegram).
// Secrets are write-only; untouched inputs preserve saved credentials, while
// an explicit Remove action sends "" on save.
import { useEffect, useRef, useState } from 'react'
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { CheckCircle2, ChevronDown, CircleDashed, Send } from 'lucide-react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { N_ } from '@/lib/n'
import {
  NOTIFY_CHANNELS,
  buildNotificationUpdate,
  draftFromSettings,
  notificationsDirty,
  runChannelTest,
  validateNotificationDraft,
  type NotificationDraft,
  type NotifyChannel,
  type SecretDraft,
} from '@/lib/notifications'
import { Q, S, editorBody, guardLeaving, type NotificationSettings } from '@/lib/settings'
import { cn } from '@/lib/utils'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader } from '@/components/ui/card'
import { Checkbox } from '@/components/ui/checkbox'
import { Collapsible, CollapsibleContent } from '@/components/ui/collapsible'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { confirm } from './Confirm'
import { Body, Field, Footer, Loading, Problem, Section, Select, Win, useErr, useFresh, type WinProps } from './parts'

const CHANNEL_LABEL: Record<NotifyChannel, string> = {
  ntfy: N_('ntfy'),
  email: N_('Email (SMTP)'),
  webhook: N_('Custom webhook'),
  zalo: N_('Zalo (zalo-bot)'),
  telegram: N_('Telegram'),
}

const NTFY_PRIORITIES: readonly [string, string][] = [
  ['min', N_('Minimum')],
  ['low', N_('Low')],
  ['default', N_('Default')],
  ['high', N_('High')],
  ['max', N_('Max')],
]

const TLS_MODES: readonly [string, string][] = [
  ['starttls', N_('STARTTLS (587)')],
  ['tls', N_('TLS (465)')],
  ['none', N_('Plain (no TLS)')],
]

export function NotificationsWindow(p: WinProps) {
  const { t } = useTranslation()
  return (
    <Win
      {...p}
      wide
      title={t('Notifications')}
      intro={t('Get daily alerts for new jobs found today and jobs closing within 7 days.')}
    >
      <NotificationsBody close={() => p.onOpenChange(false)} />
    </Win>
  )
}

function NotificationsBody({ close }: { close: () => void }) {
  const { t } = useTranslation()
  const err = useErr()
  const q = useFresh(Q.notifications, S.notifications)
  const show = editorBody({ loaded: q.ready, failed: q.isError })
  if (show === 'editor' && q.ready) return <NotificationsEditor saved={q.data} close={close} />
  if (show === 'problem') {
    return (
      <Body>
        <Problem>{t("Couldn't load notification settings: {error}", { error: err(q.error) })}</Problem>
      </Body>
    )
  }
  return (
    <Body>
      <Loading />
    </Body>
  )
}

function SecretField({
  id,
  label,
  saved,
  draft,
  clearHint,
  onChange,
}: {
  id: string
  label: string
  saved: boolean
  draft: SecretDraft
  clearHint?: string
  onChange: (next: SecretDraft) => void
}) {
  const { t } = useTranslation()
  const hint = draft.clear ? (
    <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
      <span>{clearHint ?? t('Saved secret will be removed when you save.')}</span>
      <Button type="button" variant="link" size="inline" onClick={() => onChange({ value: '', clear: false })}>
        {t('Undo')}
      </Button>
    </span>
  ) : saved ? (
    <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
      <span>{t('Saved (hidden). Leave blank to keep.')}</span>
      <Button type="button" variant="link" size="inline" onClick={() => onChange({ value: '', clear: true })}>
        {t('Remove')}
      </Button>
    </span>
  ) : (
    t('Not set.')
  )

  return (
    <Field label={label} hint={hint} htmlFor={id}>
      <Input
        id={id}
        type="password"
        autoComplete="new-password"
        value={draft.value}
        onChange={e => onChange({ value: e.target.value, clear: false })}
        placeholder={saved ? t('Enter a new value to replace') : t('Paste secret')}
        className="h-11"
      />
    </Field>
  )
}

export function NotificationsEditor({ saved, close }: { saved: NotificationSettings; close: () => void }) {
  const { t } = useTranslation()
  const err = useErr()
  const qc = useQueryClient()

  const [draft, setDraft] = useState<NotificationDraft>(() => draftFromSettings(saved))
  const [expanded, setExpanded] = useState<Record<NotifyChannel, boolean>>(() => ({
    ntfy: saved.ntfy.enabled,
    email: saved.email.enabled,
    webhook: saved.webhook.enabled,
    zalo: saved.zalo.enabled,
    telegram: saved.telegram.enabled,
  }))
  const [formError, setFormError] = useState<string | null>(null)
  const [channelErrors, setChannelErrors] = useState<Partial<Record<NotifyChannel, string>>>({})
  const [testing, setTesting] = useState<NotifyChannel | null>(null)

  const savedRef = useRef(saved)
  const draftRef = useRef(draft)
  draftRef.current = draft

  useEffect(
    () =>
      guardLeaving(async () => {
        if (!notificationsDirty(savedRef.current, draftRef.current)) return true
        return confirm({
          title: t('Drop your unsaved changes?'),
          body: t("Your notification settings have changes you haven't saved. Cancel to go back and save them."),
          ok: t('Drop changes'),
          danger: true,
        })
      }),
    [t],
  )

  const applySaved = (updated: NotificationSettings) => {
    qc.setQueryData(Q.notifications, updated)
    savedRef.current = updated
    const next = draftFromSettings(updated)
    draftRef.current = next
    setDraft(next)
  }

  const save = useMutation({
    mutationFn: S.saveNotifications,
    onSuccess: updated => {
      applySaved(updated)
      setFormError(null)
    },
    onError: e => {
      const msg = err(e)
      setFormError(msg)
      toast.error(t("Couldn't save: {error}", { error: msg }))
    },
  })

  const dirty = notificationsDirty(savedRef.current, draft)
  const busy = save.isPending || testing !== null

  const updateDraft = (fn: (prev: NotificationDraft) => NotificationDraft) => {
    setDraft(prev => {
      const next = fn(prev)
      draftRef.current = next
      return next
    })
  }

  const setChannelEnabled = (ch: NotifyChannel, enabled: boolean) => {
    updateDraft(prev => ({
      ...prev,
      [ch]: { ...prev[ch], enabled },
    }))
    if (enabled) {
      setExpanded(prev => ({ ...prev, [ch]: true }))
    }
  }

  const handleSave = () => {
    const errKey = validateNotificationDraft(draft)
    if (errKey) {
      const msg = t(errKey)
      setFormError(msg)
      toast.error(msg)
      return
    }
    setFormError(null)
    const patch = buildNotificationUpdate(savedRef.current, draft)
    save.mutate(patch, {
      onSuccess: () => {
        toast.success(t('Saved'))
      },
    })
  }

  const handleTest = async (ch: NotifyChannel) => {
    setTesting(ch)
    setChannelErrors(prev => ({ ...prev, [ch]: undefined }))
    setFormError(null)
    const result = await runChannelTest(ch, {
      saved: savedRef.current,
      draft,
      save: u => save.mutateAsync(u),
      sendTest: c => S.testNotification(c),
    })
    setTesting(null)
    if (result.ok) {
      toast.success(t('Test notification sent via {channel}.', { channel: t(CHANNEL_LABEL[ch]) }))
      return
    }
    if (result.stage === 'validate' && result.errorKey) {
      const msg = t(result.errorKey)
      setFormError(msg)
      toast.error(msg)
      return
    }
    if (result.stage === 'save') {
      return
    }
    const msg = err(result.error)
    setChannelErrors(prev => ({ ...prev, [ch]: msg }))
    toast.error(t('Test failed: {error}', { error: msg }))
  }

  const savedNow = savedRef.current
  const priorityKnown = NTFY_PRIORITIES.some(([v]) => v === draft.ntfy.priority)

  return (
    <>
      <Body>
        <Section title={t('Daily schedule')}>
          <label
            htmlFor="notify-enabled"
            className="flex min-h-11 cursor-pointer items-center justify-between gap-3 rounded-lg border px-3 py-2"
          >
            <span className="min-w-0 flex-1">
              <span className="block font-semibold">{t('Enable daily alerts')}</span>
              <span className="block text-small text-muted-foreground">
                {t('Send a daily summary of new jobs found today and jobs closing within 7 days.')}
              </span>
            </span>
            <Switch
              id="notify-enabled"
              checked={draft.enabled}
              onCheckedChange={checked => updateDraft(d => ({ ...d, enabled: checked }))}
            />
          </label>

          <Field
            label={t('Daily send time')}
            hint={t('24-hour local time (HH:MM), e.g. 09:00.')}
            htmlFor="notify-schedule-time"
          >
            <Input
              id="notify-schedule-time"
              type="time"
              value={draft.schedule_time}
              onChange={e => updateDraft(d => ({ ...d, schedule_time: e.target.value }))}
              className="h-11 w-36"
            />
          </Field>

          <label htmlFor="notify-closing-ab" className="flex min-h-11 cursor-pointer items-center gap-3">
            <Checkbox
              id="notify-closing-ab"
              checked={draft.closing_only_ab}
              onCheckedChange={checked => updateDraft(d => ({ ...d, closing_only_ab: checked === true }))}
              className="size-5"
            />
            <span>{t('Only remind about A and B rated closing jobs')}</span>
          </label>
        </Section>

        <Section title={t('Delivery channels')}>
          <p className="text-small text-muted-foreground">
            {t('Turn on one or more channels. Click Send test on any channel to verify delivery (unsaved changes are saved first).')}
          </p>

          <div className="space-y-3">
            {NOTIFY_CHANNELS.map(ch => {
              const title = t(CHANNEL_LABEL[ch])
              const enabled = draft[ch].enabled
              const isOpen = expanded[ch]
              const channelError = channelErrors[ch]

              return (
                <Collapsible
                  key={ch}
                  open={isOpen}
                  onOpenChange={open => setExpanded(prev => ({ ...prev, [ch]: open }))}
                >
                  <Card size="sm">
                    <CardHeader>
                      <div className="flex items-center justify-between gap-3">
                        <button
                          type="button"
                          aria-expanded={isOpen}
                          onClick={() => setExpanded(prev => ({ ...prev, [ch]: !prev[ch] }))}
                          className="flex min-h-11 min-w-0 flex-1 items-center gap-2 text-left"
                        >
                          <ChevronDown
                            className={cn('size-4 shrink-0 text-muted-foreground transition-transform', isOpen && 'rotate-180')}
                            aria-hidden
                          />
                          <span className="font-semibold">{title}</span>
                          <span className={cn('inline-flex items-center gap-1 text-small', enabled ? 'text-success' : 'text-muted-foreground')}>
                            {enabled ? <CheckCircle2 className="size-4" aria-hidden /> : <CircleDashed className="size-4" aria-hidden />}
                            {enabled ? t('On') : t('Off')}
                          </span>
                        </button>
                        <Switch
                          checked={enabled}
                          onCheckedChange={on => setChannelEnabled(ch, on)}
                          aria-label={t('Enable {channel}', { channel: title })}
                        />
                      </div>
                    </CardHeader>

                    <CollapsibleContent>
                      <CardContent>
                        <div className="space-y-4 border-t pt-4">
                          {ch === 'ntfy' && (
                          <>
                            <Field
                              label={t('Server URL')}
                              hint={t('Public ntfy server URL, e.g. https://ntfy.sh')}
                              htmlFor="ntfy-url"
                            >
                              <Input
                                id="ntfy-url"
                                type="url"
                                value={draft.ntfy.url}
                                onChange={e => updateDraft(d => ({ ...d, ntfy: { ...d.ntfy, url: e.target.value } }))}
                                placeholder="https://ntfy.sh"
                                className="h-11"
                              />
                            </Field>
                            <div className="grid gap-4 sm:grid-cols-2">
                              <Field label={t('Topic')} htmlFor="ntfy-topic">
                                <Input
                                  id="ntfy-topic"
                                  value={draft.ntfy.topic}
                                  onChange={e => updateDraft(d => ({ ...d, ntfy: { ...d.ntfy, topic: e.target.value } }))}
                                  placeholder="braveduck-jobs"
                                  className="h-11"
                                />
                              </Field>
                              <Field label={t('Priority')} htmlFor="ntfy-priority">
                                <Select
                                  id="ntfy-priority"
                                  value={draft.ntfy.priority}
                                  onChange={e => updateDraft(d => ({ ...d, ntfy: { ...d.ntfy, priority: e.target.value } }))}
                                  className="w-full"
                                >
                                  {NTFY_PRIORITIES.map(([val, labelKey]) => (
                                    <option key={val} value={val}>
                                      {t(labelKey)}
                                    </option>
                                  ))}
                                  {!priorityKnown && draft.ntfy.priority && (
                                    <option value={draft.ntfy.priority}>{draft.ntfy.priority}</option>
                                  )}
                                </Select>
                              </Field>
                            </div>
                            <SecretField
                              id="ntfy-token"
                              label={t('Access token (optional)')}
                              saved={savedNow.ntfy.token_saved}
                              draft={draft.ntfy.token}
                              onChange={token => updateDraft(d => ({ ...d, ntfy: { ...d.ntfy, token } }))}
                            />
                          </>
                        )}

                        {ch === 'email' && (
                          <>
                            <div className="grid gap-4 sm:grid-cols-2">
                              <Field label={t('SMTP host')} htmlFor="email-host">
                                <Input
                                  id="email-host"
                                  value={draft.email.host}
                                  onChange={e => updateDraft(d => ({ ...d, email: { ...d.email, host: e.target.value } }))}
                                  placeholder="smtp.gmail.com"
                                  className="h-11"
                                />
                              </Field>
                              <Field label={t('SMTP port')} htmlFor="email-port">
                                <Input
                                  id="email-port"
                                  type="number"
                                  min={1}
                                  max={65535}
                                  value={draft.email.port}
                                  onChange={e => updateDraft(d => ({ ...d, email: { ...d.email, port: e.target.value } }))}
                                  placeholder="587"
                                  className="h-11"
                                />
                              </Field>
                            </div>
                            <Field label={t('Encryption')} htmlFor="email-tls">
                              <Select
                                id="email-tls"
                                value={draft.email.tls_mode}
                                onChange={e => updateDraft(d => ({ ...d, email: { ...d.email, tls_mode: e.target.value } }))}
                                className="w-full"
                              >
                                {TLS_MODES.map(([val, labelKey]) => (
                                  <option key={val} value={val}>
                                    {t(labelKey)}
                                  </option>
                                ))}
                              </Select>
                            </Field>
                            <div className="grid gap-4 sm:grid-cols-2">
                              <Field label={t('SMTP username (optional)')} htmlFor="email-username">
                                <Input
                                  id="email-username"
                                  autoComplete="off"
                                  value={draft.email.username}
                                  onChange={e => updateDraft(d => ({ ...d, email: { ...d.email, username: e.target.value } }))}
                                  className="h-11"
                                />
                              </Field>
                              <SecretField
                                id="email-password"
                                label={t('SMTP password (optional)')}
                                saved={savedNow.email.password_saved}
                                draft={draft.email.password}
                                onChange={password => updateDraft(d => ({ ...d, email: { ...d.email, password } }))}
                              />
                            </div>
                            <div className="grid gap-4 sm:grid-cols-2">
                              <Field label={t('From address')} htmlFor="email-from">
                                <Input
                                  id="email-from"
                                  type="email"
                                  value={draft.email.from}
                                  onChange={e => updateDraft(d => ({ ...d, email: { ...d.email, from: e.target.value } }))}
                                  placeholder="alerts@example.com"
                                  className="h-11"
                                />
                              </Field>
                              <Field label={t('To address')} htmlFor="email-to">
                                <Input
                                  id="email-to"
                                  type="email"
                                  value={draft.email.to}
                                  onChange={e => updateDraft(d => ({ ...d, email: { ...d.email, to: e.target.value } }))}
                                  placeholder="you@example.com"
                                  className="h-11"
                                />
                              </Field>
                            </div>
                          </>
                        )}

                        {ch === 'webhook' && (
                          <>
                            <Field label={t('Webhook URL')} htmlFor="webhook-url">
                              <Input
                                id="webhook-url"
                                type="url"
                                value={draft.webhook.url}
                                onChange={e => updateDraft(d => ({ ...d, webhook: { ...d.webhook, url: e.target.value } }))}
                                placeholder="https://example.com/webhook"
                                className="h-11"
                              />
                            </Field>
                            <SecretField
                              id="webhook-secret"
                              label={t('Webhook secret (optional)')}
                              saved={savedNow.webhook.secret_saved}
                              draft={draft.webhook.secret}
                              onChange={secret => updateDraft(d => ({ ...d, webhook: { ...d.webhook, secret } }))}
                            />
                          </>
                        )}

                        {ch === 'zalo' && (
                          <>
                            <Field
                              label={t('Zalo alert URL')}
                              hint={t('Your zalo-bot /alerts endpoint.')}
                              htmlFor="zalo-endpoint-url"
                            >
                              <Input
                                id="zalo-endpoint-url"
                                type="url"
                                value={draft.zalo.endpoint_url}
                                onChange={e => updateDraft(d => ({ ...d, zalo: { ...d.zalo, endpoint_url: e.target.value } }))}
                                placeholder="http://127.0.0.1:8790/alerts/jobs"
                                className="h-11"
                              />
                            </Field>
                            <SecretField
                              id="zalo-token"
                              label={t('Bearer token')}
                              saved={savedNow.zalo.token_saved}
                              draft={draft.zalo.token}
                              clearHint={t('Clearing this token turns Zalo off when you save.')}
                              onChange={token => updateDraft(d => ({ ...d, zalo: { ...d.zalo, token } }))}
                            />
                          </>
                        )}

                        {ch === 'telegram' && (
                          <>
                            <Field label={t('Chat ID')} htmlFor="telegram-chat-id">
                              <Input
                                id="telegram-chat-id"
                                value={draft.telegram.chat_id}
                                onChange={e => updateDraft(d => ({ ...d, telegram: { ...d.telegram, chat_id: e.target.value } }))}
                                placeholder="123456789"
                                className="h-11"
                              />
                            </Field>
                            <SecretField
                              id="telegram-bot-token"
                              label={t('Bot token')}
                              saved={savedNow.telegram.bot_token_saved}
                              draft={draft.telegram.bot_token}
                              clearHint={t('Clearing this token turns Telegram off when you save.')}
                              onChange={bot_token => updateDraft(d => ({ ...d, telegram: { ...d.telegram, bot_token } }))}
                            />
                            <Field
                              label={t('API base URL (optional)')}
                              hint={t('Defaults to https://api.telegram.org.')}
                              htmlFor="telegram-api-base"
                            >
                              <Input
                                id="telegram-api-base"
                                type="url"
                                value={draft.telegram.api_base}
                                onChange={e => updateDraft(d => ({ ...d, telegram: { ...d.telegram, api_base: e.target.value } }))}
                                placeholder="https://api.telegram.org"
                                className="h-11"
                              />
                            </Field>
                          </>
                        )}

                        <div className="flex flex-wrap items-center gap-2 pt-1">
                          <Button
                            type="button"
                            variant="outline"
                            className="h-11"
                            disabled={busy}
                            onClick={() => void handleTest(ch)}
                          >
                            <Send className="size-4" aria-hidden />
                            {testing === ch ? t('Sending test…') : t('Send test')}
                          </Button>
                        </div>

                          {channelError && <Problem>{channelError}</Problem>}
                        </div>
                      </CardContent>
                    </CollapsibleContent>
                  </Card>
                </Collapsible>
              )
            })}
          </div>
        </Section>

        {formError && <Problem>{formError}</Problem>}
      </Body>

      <Footer>
        <Button type="button" variant="outline" className="h-11" onClick={close}>
          {t('Close')}
        </Button>
        <Button type="button" className="h-11" disabled={busy || !dirty} onClick={handleSave}>
          {save.isPending ? t('Saving…') : t('Save')}
        </Button>
      </Footer>
    </>
  )
}
