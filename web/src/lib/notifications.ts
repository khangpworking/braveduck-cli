// Pure state, diff, validation, and save-before-test helpers for the
// Notifications settings window.
import { N_ } from './n'
import type {
  EmailUpdate,
  NotificationSettings,
  NotificationTestReply,
  NotificationUpdate,
  NtfyUpdate,
  TelegramUpdate,
  WebhookUpdate,
  ZaloUpdate,
} from './settings'

export type NotifyChannel = 'ntfy' | 'email' | 'webhook' | 'zalo' | 'telegram'

export const NOTIFY_CHANNELS: readonly NotifyChannel[] = [
  'ntfy',
  'email',
  'webhook',
  'zalo',
  'telegram',
]

export const DEFAULT_SCHEDULE_TIME = '09:00'
export const DEFAULT_NTFY_PRIORITY = 'default'
export const DEFAULT_EMAIL_PORT = 587
export const DEFAULT_EMAIL_TLS_MODE = 'starttls'
export const DEFAULT_TELEGRAM_API_BASE = 'https://api.telegram.org'

export interface SecretDraft {
  value: string
  clear: boolean
}

export interface NotificationDraft {
  enabled: boolean
  schedule_time: string
  closing_only_ab: boolean
  ntfy: {
    enabled: boolean
    url: string
    topic: string
    priority: string
    token: SecretDraft
  }
  email: {
    enabled: boolean
    host: string
    port: string
    tls_mode: string
    username: string
    password: SecretDraft
    from: string
    to: string
  }
  webhook: {
    enabled: boolean
    url: string
    secret: SecretDraft
  }
  zalo: {
    enabled: boolean
    endpoint_url: string
    token: SecretDraft
  }
  telegram: {
    enabled: boolean
    chat_id: string
    api_base: string
    bot_token: SecretDraft
  }
}

export const emptySecretDraft = (): SecretDraft => ({ value: '', clear: false })

export function defaultNotificationSettings(): NotificationSettings {
  return {
    enabled: false,
    schedule_time: DEFAULT_SCHEDULE_TIME,
    closing_only_ab: false,
    ntfy: { enabled: false, url: '', topic: '', priority: DEFAULT_NTFY_PRIORITY, token_saved: false },
    email: {
      enabled: false,
      host: '',
      port: DEFAULT_EMAIL_PORT,
      tls_mode: DEFAULT_EMAIL_TLS_MODE,
      username: '',
      from: '',
      to: '',
      password_saved: false,
    },
    webhook: { enabled: false, url: '', secret_saved: false },
    zalo: { enabled: false, endpoint_url: '', token_saved: false },
    telegram: {
      enabled: false,
      chat_id: '',
      api_base: DEFAULT_TELEGRAM_API_BASE,
      bot_token_saved: false,
    },
  }
}

export function draftFromSettings(s: NotificationSettings): NotificationDraft {
  return {
    enabled: s.enabled,
    schedule_time: s.schedule_time || DEFAULT_SCHEDULE_TIME,
    closing_only_ab: s.closing_only_ab,
    ntfy: {
      enabled: s.ntfy.enabled,
      url: s.ntfy.url,
      topic: s.ntfy.topic,
      priority: s.ntfy.priority || DEFAULT_NTFY_PRIORITY,
      token: emptySecretDraft(),
    },
    email: {
      enabled: s.email.enabled,
      host: s.email.host,
      port: String(s.email.port > 0 ? s.email.port : DEFAULT_EMAIL_PORT),
      tls_mode: s.email.tls_mode || DEFAULT_EMAIL_TLS_MODE,
      username: s.email.username,
      password: emptySecretDraft(),
      from: s.email.from,
      to: s.email.to,
    },
    webhook: {
      enabled: s.webhook.enabled,
      url: s.webhook.url,
      secret: emptySecretDraft(),
    },
    zalo: {
      enabled: s.zalo.enabled,
      endpoint_url: s.zalo.endpoint_url,
      token: emptySecretDraft(),
    },
    telegram: {
      enabled: s.telegram.enabled,
      chat_id: s.telegram.chat_id,
      api_base: s.telegram.api_base || DEFAULT_TELEGRAM_API_BASE,
      bot_token: emptySecretDraft(),
    },
  }
}

/**
 * Serializes a write-only secret slot for PUT /api/notifications:
 * - non-empty string -> replace with exact value (never trimmed into "")
 * - clear: true -> "" (clear saved secret)
 * - otherwise -> undefined (preserve saved secret)
 */
export function secretPatch(d: SecretDraft): string | undefined {
  if (d.value !== '') return d.value
  if (d.clear) return ''
  return undefined
}

export function hasWhitespaceOrControl(v: string): boolean {
  if (/\s/.test(v)) return true
  for (let i = 0; i < v.length; i++) {
    const code = v.charCodeAt(i)
    if (code <= 0x1f || code === 0x7f) return true
  }
  return false
}

export function isValidScheduleTime(v: string): boolean {
  return /^([01]\d|2[0-3]):[0-5]\d$/.test(v)
}

export function parsePort(raw: string): number | null {
  const s = raw.trim()
  if (!/^\d+$/.test(s)) return null
  const n = Number(s)
  return Number.isInteger(n) && n >= 1 && n <= 65535 ? n : null
}

function secretDirty(d: SecretDraft): boolean {
  return d.value !== '' || d.clear
}

export function notificationsDirty(saved: NotificationSettings, draft: NotificationDraft): boolean {
  const savedSchedule = saved.schedule_time || DEFAULT_SCHEDULE_TIME
  const savedPriority = saved.ntfy.priority || DEFAULT_NTFY_PRIORITY
  const savedPort = String(saved.email.port > 0 ? saved.email.port : DEFAULT_EMAIL_PORT)
  const savedTLS = saved.email.tls_mode || DEFAULT_EMAIL_TLS_MODE
  const savedAPIBase = saved.telegram.api_base || DEFAULT_TELEGRAM_API_BASE

  if (draft.enabled !== saved.enabled) return true
  if (draft.schedule_time.trim() !== savedSchedule) return true
  if (draft.closing_only_ab !== saved.closing_only_ab) return true

  if (
    draft.ntfy.enabled !== saved.ntfy.enabled ||
    draft.ntfy.url.trim() !== saved.ntfy.url ||
    draft.ntfy.topic.trim() !== saved.ntfy.topic ||
    draft.ntfy.priority !== savedPriority ||
    secretDirty(draft.ntfy.token)
  ) {
    return true
  }

  if (
    draft.email.enabled !== saved.email.enabled ||
    draft.email.host.trim() !== saved.email.host ||
    draft.email.port.trim() !== savedPort ||
    draft.email.tls_mode !== savedTLS ||
    draft.email.username.trim() !== saved.email.username ||
    draft.email.from.trim() !== saved.email.from ||
    draft.email.to.trim() !== saved.email.to ||
    secretDirty(draft.email.password)
  ) {
    return true
  }

  if (
    draft.webhook.enabled !== saved.webhook.enabled ||
    draft.webhook.url.trim() !== saved.webhook.url ||
    secretDirty(draft.webhook.secret)
  ) {
    return true
  }

  if (
    draft.zalo.enabled !== saved.zalo.enabled ||
    draft.zalo.endpoint_url.trim() !== saved.zalo.endpoint_url ||
    secretDirty(draft.zalo.token)
  ) {
    return true
  }

  if (
    draft.telegram.enabled !== saved.telegram.enabled ||
    draft.telegram.chat_id.trim() !== saved.telegram.chat_id ||
    draft.telegram.api_base.trim() !== savedAPIBase ||
    secretDirty(draft.telegram.bot_token)
  ) {
    return true
  }

  return false
}

export function validateNotificationDraft(draft: NotificationDraft): string | null {
  if (!isValidScheduleTime(draft.schedule_time.trim())) {
    return N_('Daily send time must be HH:MM (00:00 to 23:59).')
  }

  const secretSlots = [
    draft.ntfy.token,
    draft.email.password,
    draft.webhook.secret,
    draft.zalo.token,
    draft.telegram.bot_token,
  ]
  for (const s of secretSlots) {
    if (s.value !== '' && hasWhitespaceOrControl(s.value)) {
      return N_('Secrets and tokens cannot contain spaces or control characters.')
    }
  }

  if (draft.email.enabled || draft.email.host.trim() !== '') {
    if (parsePort(draft.email.port) === null) {
      return N_('SMTP port must be a number between 1 and 65535.')
    }
  }

  return null
}

export function buildNotificationUpdate(saved: NotificationSettings, draft: NotificationDraft): NotificationUpdate {
  const out: NotificationUpdate = {}
  const savedSchedule = saved.schedule_time || DEFAULT_SCHEDULE_TIME
  const savedPriority = saved.ntfy.priority || DEFAULT_NTFY_PRIORITY
  const savedPort = saved.email.port > 0 ? saved.email.port : DEFAULT_EMAIL_PORT
  const savedTLS = saved.email.tls_mode || DEFAULT_EMAIL_TLS_MODE
  const savedAPIBase = saved.telegram.api_base || DEFAULT_TELEGRAM_API_BASE

  if (draft.enabled !== saved.enabled) out.enabled = draft.enabled
  const schedule = draft.schedule_time.trim()
  if (schedule !== savedSchedule) out.schedule_time = schedule
  if (draft.closing_only_ab !== saved.closing_only_ab) out.closing_only_ab = draft.closing_only_ab

  const ntfy: NtfyUpdate = {}
  if (draft.ntfy.enabled !== saved.ntfy.enabled) ntfy.enabled = draft.ntfy.enabled
  if (draft.ntfy.url.trim() !== saved.ntfy.url) ntfy.url = draft.ntfy.url.trim()
  if (draft.ntfy.topic.trim() !== saved.ntfy.topic) ntfy.topic = draft.ntfy.topic.trim()
  if (draft.ntfy.priority !== savedPriority) ntfy.priority = draft.ntfy.priority
  const ntfyToken = secretPatch(draft.ntfy.token)
  if (ntfyToken !== undefined) ntfy.token = ntfyToken
  if (Object.keys(ntfy).length > 0) out.ntfy = ntfy

  const email: EmailUpdate = {}
  if (draft.email.enabled !== saved.email.enabled) email.enabled = draft.email.enabled
  if (draft.email.host.trim() !== saved.email.host) email.host = draft.email.host.trim()
  const port = parsePort(draft.email.port)
  if (port !== null && port !== savedPort) email.port = port
  if (draft.email.tls_mode !== savedTLS) email.tls_mode = draft.email.tls_mode
  if (draft.email.username.trim() !== saved.email.username) email.username = draft.email.username.trim()
  if (draft.email.from.trim() !== saved.email.from) email.from = draft.email.from.trim()
  if (draft.email.to.trim() !== saved.email.to) email.to = draft.email.to.trim()
  const emailPassword = secretPatch(draft.email.password)
  if (emailPassword !== undefined) email.password = emailPassword
  if (Object.keys(email).length > 0) out.email = email

  const webhook: WebhookUpdate = {}
  if (draft.webhook.enabled !== saved.webhook.enabled) webhook.enabled = draft.webhook.enabled
  if (draft.webhook.url.trim() !== saved.webhook.url) webhook.url = draft.webhook.url.trim()
  const webhookSecret = secretPatch(draft.webhook.secret)
  if (webhookSecret !== undefined) webhook.secret = webhookSecret
  if (Object.keys(webhook).length > 0) out.webhook = webhook

  const zalo: ZaloUpdate = {}
  if (draft.zalo.enabled !== saved.zalo.enabled) zalo.enabled = draft.zalo.enabled
  if (draft.zalo.endpoint_url.trim() !== saved.zalo.endpoint_url) zalo.endpoint_url = draft.zalo.endpoint_url.trim()
  const zaloToken = secretPatch(draft.zalo.token)
  if (zaloToken !== undefined) zalo.token = zaloToken
  if (Object.keys(zalo).length > 0) out.zalo = zalo

  const telegram: TelegramUpdate = {}
  if (draft.telegram.enabled !== saved.telegram.enabled) telegram.enabled = draft.telegram.enabled
  if (draft.telegram.chat_id.trim() !== saved.telegram.chat_id) telegram.chat_id = draft.telegram.chat_id.trim()
  const apiBase = draft.telegram.api_base.trim() || DEFAULT_TELEGRAM_API_BASE
  if (apiBase !== savedAPIBase) telegram.api_base = apiBase
  const botToken = secretPatch(draft.telegram.bot_token)
  if (botToken !== undefined) telegram.bot_token = botToken
  if (Object.keys(telegram).length > 0) out.telegram = telegram

  return out
}

export interface ChannelTestDeps {
  saved: NotificationSettings
  draft: NotificationDraft
  save: (u: NotificationUpdate) => Promise<NotificationSettings>
  sendTest: (channel: NotifyChannel) => Promise<NotificationTestReply>
}

export type ChannelTestResult =
  | { ok: true; updated?: NotificationSettings }
  | { ok: false; stage: 'validate' | 'save' | 'test'; updated?: NotificationSettings; errorKey?: string; error?: unknown }

/**
 * Tests a channel against persisted DB state. If the draft has unsaved edits,
 * validates and saves them via PUT /api/notifications before calling
 * POST /api/notifications/test, aborting on validation or save errors.
 */
export async function runChannelTest(
  channel: NotifyChannel,
  deps: ChannelTestDeps,
): Promise<ChannelTestResult> {
  let updated: NotificationSettings | undefined
  if (notificationsDirty(deps.saved, deps.draft)) {
    const errorKey = validateNotificationDraft(deps.draft)
    if (errorKey) {
      return { ok: false, stage: 'validate', errorKey }
    }
    try {
      updated = await deps.save(buildNotificationUpdate(deps.saved, deps.draft))
    } catch (error) {
      return { ok: false, stage: 'save', error }
    }
  }
  try {
    await deps.sendTest(channel)
    return { ok: true, updated }
  } catch (error) {
    return { ok: false, stage: 'test', updated, error }
  }
}
