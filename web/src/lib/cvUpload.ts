// Uploading the base CV. One upload goes:
//
//	uploading → uploaded
//	uploading → asking ("replace About me?", the server answered 409 with
//	            code ABOUT_ME_FILLED; any other 409 is a problem)
//	          → uploading again with replace → uploaded
//	          → kept (the user said no: nothing changes)
//	uploading → problem (any other error, shown under the button)
//
// The button reads "Uploading…" while asking, as it always did.
import { ApiError } from './api'

/** The server's code on the 409 that means "About me already has text"
 * (internal/api/basecv.go). */
export const ABOUT_ME_FILLED = 'about_me_filled'

/** Sends the CV; when About me already has text asks the user and, on yes, sends it again with
 * replace. Resolves null when the user keeps what's there. */
export async function uploadAsking<T>(
  send: (replace: boolean) => Promise<T>,
  ask: (e: ApiError) => Promise<boolean>,
): Promise<T | null> {
  try {
    return await send(false)
  } catch (e) {
    if (!(e instanceof ApiError && e.status === 409 && e.body.code === ABOUT_ME_FILLED)) throw e
    if (!(await ask(e))) return null
    return send(true)
  }
}

/** The problem line for a failed upload: the translated server text, or,
 * untranslated, the text without its "invalid input: " prefix (translated). */
export function uploadProblem(message: string, t: (s: string) => string): string {
  const full = t(message)
  return full !== message ? full : t(message.replace(/^invalid input: /, ''))
}
