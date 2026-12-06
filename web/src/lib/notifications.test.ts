import { describe, expect, test } from 'vitest'
import {
  buildNotificationUpdate,
  defaultNotificationSettings,
  draftFromSettings,
  hasWhitespaceOrControl,
  isValidScheduleTime,
  notificationsDirty,
  parsePort,
  runChannelTest,
  secretPatch,
  validateNotificationDraft,
} from './notifications'
import type { NotificationSettings, NotificationUpdate } from './settings'

describe('notifications draft and defaults', () => {
  test('draftFromSettings initializes empty write-only secrets and clean dirty state', () => {
    const saved = defaultNotificationSettings()
    const draft = draftFromSettings(saved)

    expect(draft.schedule_time).toBe('09:00')
    expect(draft.ntfy.priority).toBe('default')
    expect(draft.email.port).toBe('587')
    expect(draft.email.tls_mode).toBe('starttls')
    expect(draft.telegram.api_base).toBe('https://api.telegram.org')
    expect(draft.ntfy.token).toEqual({ value: '', clear: false })
    expect(draft.email.password).toEqual({ value: '', clear: false })
    expect(draft.webhook.secret).toEqual({ value: '', clear: false })
    expect(draft.zalo.token).toEqual({ value: '', clear: false })
    expect(draft.telegram.bot_token).toEqual({ value: '', clear: false })
    expect(notificationsDirty(saved, draft)).toBe(false)
  })

  test('draftFromSettings applies fallbacks when server returns zero/empty defaults', () => {
    const saved = defaultNotificationSettings()
    saved.schedule_time = ''
    saved.email.port = 0
    saved.email.tls_mode = ''
    saved.ntfy.priority = ''
    saved.telegram.api_base = ''

    const draft = draftFromSettings(saved)
    expect(draft.schedule_time).toBe('09:00')
    expect(draft.email.port).toBe('587')
    expect(draft.email.tls_mode).toBe('starttls')
    expect(draft.ntfy.priority).toBe('default')
    expect(draft.telegram.api_base).toBe('https://api.telegram.org')
    expect(notificationsDirty(saved, draft)).toBe(false)
  })
})

describe('write-only secret handling', () => {
  test('secretPatch distinguishes preserve (undefined), replace (exact value), and clear ("")', () => {
    expect(secretPatch({ value: '', clear: false })).toBeUndefined()
    expect(secretPatch({ value: '', clear: true })).toBe('')
    expect(secretPatch({ value: 'tk_abc123', clear: false })).toBe('tk_abc123')
    // Must never trim spaces into "" and accidentally wipe a saved secret
    expect(secretPatch({ value: '   ', clear: false })).toBe('   ')
    expect(secretPatch({ value: 'new-secret', clear: true })).toBe('new-secret')
  })

  test('buildNotificationUpdate omits untouched secrets and channels', () => {
    const saved = defaultNotificationSettings()
    saved.ntfy.token_saved = true
    saved.email.password_saved = true
    saved.webhook.secret_saved = true
    saved.zalo.token_saved = true
    saved.telegram.bot_token_saved = true

    const draft = draftFromSettings(saved)
    draft.ntfy.topic = '  my-topic  '

    const patch = buildNotificationUpdate(saved, draft)
    expect(patch).toEqual({ ntfy: { topic: 'my-topic' } })
    expect(patch.ntfy?.token).toBeUndefined()
    expect(patch.email).toBeUndefined()
    expect(patch.webhook).toBeUndefined()
    expect(patch.zalo).toBeUndefined()
    expect(patch.telegram).toBeUndefined()
  })

  test('buildNotificationUpdate emits "" on explicit clear and exact value on replace across all channels', () => {
    const saved = defaultNotificationSettings()
    saved.ntfy.token_saved = true
    saved.email.password_saved = true
    saved.webhook.secret_saved = true
    saved.zalo.token_saved = true
    saved.telegram.bot_token_saved = true

    const draft = draftFromSettings(saved)
    draft.enabled = true
    draft.schedule_time = '07:30'
    draft.closing_only_ab = true
    draft.ntfy.token = { value: 'ntfy_tok', clear: false }
    draft.email.enabled = true
    draft.email.host = ' smtp.example.com '
    draft.email.port = '465'
    draft.email.tls_mode = 'tls'
    draft.email.from = ' a@example.com '
    draft.email.to = ' b@example.com '
    draft.email.password = { value: '', clear: true }
    draft.webhook.secret = { value: '', clear: true }
    draft.zalo.token = { value: '', clear: true }
    draft.telegram.bot_token = { value: '123456:ABC', clear: false }

    expect(buildNotificationUpdate(saved, draft)).toEqual({
      enabled: true,
      schedule_time: '07:30',
      closing_only_ab: true,
      ntfy: { token: 'ntfy_tok' },
      email: {
        enabled: true,
        host: 'smtp.example.com',
        port: 465,
        tls_mode: 'tls',
        from: 'a@example.com',
        to: 'b@example.com',
        password: '',
      },
      webhook: { secret: '' },
      zalo: { token: '' },
      telegram: { bot_token: '123456:ABC' },
    })
  })
})

describe('dirty detection, validation, and auto-disable sync', () => {
  test('notificationsDirty tracks schedule, closing_only_ab, channels, and secret slots', () => {
    const saved = defaultNotificationSettings()

    const dSchedule = draftFromSettings(saved)
    dSchedule.schedule_time = '08:15'
    expect(notificationsDirty(saved, dSchedule)).toBe(true)

    const dAB = draftFromSettings(saved)
    dAB.closing_only_ab = true
    expect(notificationsDirty(saved, dAB)).toBe(true)

    const dMaster = draftFromSettings(saved)
    dMaster.enabled = true
    expect(notificationsDirty(saved, dMaster)).toBe(true)

    const dEmail = draftFromSettings(saved)
    dEmail.email.port = '465'
    expect(notificationsDirty(saved, dEmail)).toBe(true)

    const dSecretClear = draftFromSettings(saved)
    dSecretClear.webhook.secret = { value: '', clear: true }
    expect(notificationsDirty(saved, dSecretClear)).toBe(true)

    const dSecretSpaces = draftFromSettings(saved)
    dSecretSpaces.ntfy.token = { value: '   ', clear: false }
    expect(notificationsDirty(saved, dSecretSpaces)).toBe(true)
  })

  test('post-PUT auto-disable response for zalo and telegram syncs draft cleanly', () => {
    const before = defaultNotificationSettings()
    before.zalo.enabled = true
    before.zalo.endpoint_url = 'http://127.0.0.1:8790/alerts/jobs'
    before.zalo.token_saved = true
    before.telegram.enabled = true
    before.telegram.chat_id = '999'
    before.telegram.bot_token_saved = true

    const draftBefore = draftFromSettings(before)
    draftBefore.zalo.token = { value: '', clear: true }
    draftBefore.telegram.bot_token = { value: '', clear: true }
    expect(validateNotificationDraft(draftBefore)).toBeNull()
    expect(buildNotificationUpdate(before, draftBefore)).toEqual({
      zalo: { token: '' },
      telegram: { bot_token: '' },
    })

    // Server clears tokens and auto-disables zalo and telegram
    const after: NotificationSettings = {
      ...before,
      zalo: { enabled: false, endpoint_url: before.zalo.endpoint_url, token_saved: false },
      telegram: { ...before.telegram, enabled: false, bot_token_saved: false },
    }
    const synced = draftFromSettings(after)
    expect(synced.zalo.enabled).toBe(false)
    expect(synced.telegram.enabled).toBe(false)
    expect(synced.zalo.token).toEqual({ value: '', clear: false })
    expect(synced.telegram.bot_token).toEqual({ value: '', clear: false })
    expect(notificationsDirty(after, synced)).toBe(false)
  })

  test('validateNotificationDraft validates schedule_time, secret whitespace/control chars, and email port', () => {
    const base = defaultNotificationSettings()

    for (const good of ['00:00', '09:00', '23:59']) {
      expect(isValidScheduleTime(good)).toBe(true)
      const d = draftFromSettings(base)
      d.schedule_time = good
      expect(validateNotificationDraft(d)).toBeNull()
    }
    for (const bad of ['', '9:00', '24:00', '12:60', 'noon']) {
      expect(isValidScheduleTime(bad)).toBe(false)
      const d = draftFromSettings(base)
      d.schedule_time = bad
      expect(validateNotificationDraft(d)).toBe('Daily send time must be HH:MM (00:00 to 23:59).')
    }

    expect(hasWhitespaceOrControl('valid-secret_123')).toBe(false)
    expect(hasWhitespaceOrControl('has\x00null')).toBe(true)
    expect(hasWhitespaceOrControl('has\x7fdel')).toBe(true)

    const secretSetters: Array<(d: ReturnType<typeof draftFromSettings>, v: string) => void> = [
      (d, v) => { d.ntfy.token = { value: v, clear: false } },
      (d, v) => { d.email.password = { value: v, clear: false } },
      (d, v) => { d.webhook.secret = { value: v, clear: false } },
      (d, v) => { d.zalo.token = { value: v, clear: false } },
      (d, v) => { d.telegram.bot_token = { value: v, clear: false } },
    ]
    for (const set of secretSetters) {
      for (const badSecret of ['   ', 'abc def', 'tok\n', 'tok\t', 'tok\x00']) {
        const d = draftFromSettings(base)
        set(d, badSecret)
        expect(validateNotificationDraft(d)).toBe('Secrets and tokens cannot contain spaces or control characters.')
      }
    }

    expect(parsePort('1')).toBe(1)
    expect(parsePort('65535')).toBe(65535)
    expect(parsePort('0')).toBeNull()
    expect(parsePort('65536')).toBeNull()
    expect(parsePort('587.5')).toBeNull()
    expect(parsePort('abc')).toBeNull()

    const dBadPort = draftFromSettings(base)
    dBadPort.email.enabled = true
    dBadPort.email.port = '0'
    expect(validateNotificationDraft(dBadPort)).toBe('SMTP port must be a number between 1 and 65535.')

    dBadPort.email.port = '70000'
    expect(validateNotificationDraft(dBadPort)).toBe('SMTP port must be a number between 1 and 65535.')

    dBadPort.email.port = '465'
    expect(validateNotificationDraft(dBadPort)).toBeNull()
  })
})

describe('save-before-test orchestration', () => {
  test('tests directly without saving when draft is clean', async () => {
    const saved = defaultNotificationSettings()
    const draft = draftFromSettings(saved)
    const calls: string[] = []

    const res = await runChannelTest('ntfy', {
      saved,
      draft,
      save: async () => {
        calls.push('save')
        return saved
      },
      sendTest: async ch => {
        calls.push(`test:${ch}`)
        return { ok: true }
      },
    })

    expect(res).toEqual({ ok: true, updated: undefined })
    expect(calls).toEqual(['test:ntfy'])
  })

  test('saves dirty changes before calling test endpoint', async () => {
    const saved = defaultNotificationSettings()
    const draft = draftFromSettings(saved)
    draft.ntfy.enabled = true
    draft.ntfy.url = 'https://ntfy.sh'
    draft.ntfy.topic = 'jobs'

    const calls: string[] = []
    let sentPatch: NotificationUpdate | null = null
    const updated: NotificationSettings = {
      ...saved,
      ntfy: { ...saved.ntfy, enabled: true, url: 'https://ntfy.sh', topic: 'jobs' },
    }

    const res = await runChannelTest('ntfy', {
      saved,
      draft,
      save: async u => {
        calls.push('save')
        sentPatch = u
        return updated
      },
      sendTest: async ch => {
        calls.push(`test:${ch}`)
        return { ok: true }
      },
    })

    expect(res).toEqual({ ok: true, updated })
    expect(sentPatch).toEqual({ ntfy: { enabled: true, url: 'https://ntfy.sh', topic: 'jobs' } })
    expect(calls).toEqual(['save', 'test:ntfy'])
  })

  test('aborts without saving or testing on invalid dirty draft', async () => {
    const saved = defaultNotificationSettings()
    const draft = draftFromSettings(saved)
    draft.telegram.bot_token = { value: 'bad token', clear: false }

    const calls: string[] = []
    const res = await runChannelTest('telegram', {
      saved,
      draft,
      save: async () => {
        calls.push('save')
        return saved
      },
      sendTest: async () => {
        calls.push('test')
        return { ok: true }
      },
    })

    expect(res).toEqual({
      ok: false,
      stage: 'validate',
      errorKey: 'Secrets and tokens cannot contain spaces or control characters.',
    })
    expect(calls).toEqual([])
  })

  test('aborts test when save rejects and surfaces test error when delivery fails', async () => {
    const saved = defaultNotificationSettings()
    const draft = draftFromSettings(saved)
    draft.webhook.url = 'http://169.254.169.254/hook'

    const saveErr = new Error('private/metadata URL disallowed')
    let testCalled = false
    const saveFail = await runChannelTest('webhook', {
      saved,
      draft,
      save: async () => {
        throw saveErr
      },
      sendTest: async () => {
        testCalled = true
        return { ok: true }
      },
    })
    expect(saveFail).toEqual({ ok: false, stage: 'save', error: saveErr })
    expect(testCalled).toBe(false)

    const updated = { ...saved, webhook: { enabled: true, url: 'https://example.com/hook', secret_saved: false } }
    const deliveryErr = new Error('webhook returned HTTP 502')
    const testFail = await runChannelTest('webhook', {
      saved,
      draft: { ...draft, webhook: { ...draft.webhook, enabled: true, url: 'https://example.com/hook' } },
      save: async () => updated,
      sendTest: async () => {
        throw deliveryErr
      },
    })
    expect(testFail).toEqual({ ok: false, stage: 'test', updated, error: deliveryErr })
  })
})
