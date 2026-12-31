// "Log in again" for a saved job-site login that has expired. Only a
// definite session/login-expired error earns the action: network,
// upstream, timeout and unknown errors must not suggest a relogin. A bare
// "braveduck login <platform>" hint is not enough — never-connected errors
// carry it too ("log in to TopCV first — braveduck login topcv").
const EXPIRED: [RegExp, string][] = [
  [/your TopCV login has expired/i, 'topcv'],
  [/your VietnamWorks login has expired/i, 'vietnamworks'],
  [/your JobOKO login has expired/i, 'joboko'],
  [/your CareerLink login has expired/i, 'careerlink'],
]

/** The platform whose saved login definitely expired, or null. */
export function expiredLoginPlatform(message: string): string | null {
  for (const [re, id] of EXPIRED) if (re.test(message)) return id
  return null
}

/**
 * Toast options carrying the relogin action, or undefined when the error
 * is not a definite expiry — or on a hosted board for a non-owner, where
 * the login window cannot open on their computer.
 */
export function reloginToast(
  message: string,
  hosted: boolean,
  label: string,
  connect: (id: string) => void,
): { action: { label: string; onClick: () => void } } | undefined {
  if (hosted) return undefined
  const id = expiredLoginPlatform(message)
  if (!id) return undefined
  return { action: { label, onClick: () => connect(id) } }
}

/**
 * The platform a board source warning may offer relogin for: the source's
 * last error must confirm that same platform's login expired (e.g.
 * topcv-sync reporting "your TopCV login has expired"). Ordinary errors,
 * and expiry errors belonging to another platform, earn no action.
 */
export function sourceExpiredPlatform(source: string, lastError?: string): string | null {
  if (!lastError) return null
  const id = expiredLoginPlatform(lastError)
  if (!id) return null
  return source === id || source.startsWith(id + '-') ? id : null
}
