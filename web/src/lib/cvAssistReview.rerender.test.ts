// @vitest-environment jsdom
// Real rerender regression for the 6de1a7d owner review: marking T1 in
// one review, then rerendering with a new suggestion set that reuses
// T1, must not preselect or enable Apply for the unreviewed text.
import { act, createElement } from 'react'
import { createRoot, type Root } from 'react-dom/client'
import { afterEach, describe, expect, it } from 'vitest'
import { CVAssistReview } from '../components/cv/CVAssistReview'
import type { ReviewSuggestion } from './cvAssistReview'

;(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true

const first: ReviewSuggestion[] = [
  {
    id: 'T1',
    original: 'Built 3 workflows.',
    replacement: 'Delivered 3 workflows.',
    reason: 'Focus',
    evidence: ['C1'],
  },
]
const second: ReviewSuggestion[] = [
  {
    id: 'T1',
    original: 'Second draft',
    replacement: 'Unreviewed new suggestion',
    reason: 'new',
    evidence: ['C1'],
  },
]

let root: Root | null = null
let container: HTMLDivElement | null = null

function render(props: Parameters<typeof CVAssistReview>[0]) {
  if (!container) {
    container = document.createElement('div')
    document.body.appendChild(container)
    root = createRoot(container)
  }
  act(() => {
    root!.render(createElement(CVAssistReview, props))
  })
  return container
}

afterEach(() => {
  if (root) act(() => root!.unmount())
  container?.remove()
  root = null
  container = null
})

describe('CVAssistReview rerender boundary', () => {
  it('does not carry selection across reviews reusing T1 (content identity)', () => {
    const applied: string[][] = []
    const onApply = (sel: ReviewSuggestion[]) => applied.push(sel.map((s) => s.replacement))
    const el = render({ suggestions: first, lang: 'en', onApply })
    const checkbox = el.querySelector<HTMLInputElement>('input[type="checkbox"]')!
    const apply = [...el.querySelectorAll('button')].at(-1)!
    expect(checkbox.checked).toBe(false)
    expect(apply.disabled).toBe(true)
    act(() => checkbox.click())
    expect(checkbox.checked).toBe(true)
    expect(apply.disabled).toBe(false)

    // New review, same target id, different text: nothing preselected.
    render({ suggestions: second, lang: 'en', onApply })
    const checkbox2 = el.querySelector<HTMLInputElement>('input[type="checkbox"]')!
    const apply2 = [...el.querySelectorAll('button')].at(-1)!
    expect(el.textContent).toContain('Unreviewed new suggestion')
    expect(checkbox2.checked).toBe(false)
    expect(apply2.disabled).toBe(true)
    act(() => apply2.click())
    expect(applied).toEqual([])

    // Selecting in the new review applies only the new text.
    act(() => checkbox2.click())
    expect(apply2.disabled).toBe(false)
    act(() => apply2.click())
    expect(applied).toEqual([['Unreviewed new suggestion']])
  })

  it('keeps selection across equivalent rerenders, resets on new reviewId', () => {
    const el = render({ suggestions: first, reviewId: 'r1', lang: 'vi' })
    const checkbox = el.querySelector<HTMLInputElement>('input[type="checkbox"]')!
    act(() => checkbox.click())
    expect(checkbox.checked).toBe(true)
    // Same review, equivalent props: selection survives.
    render({ suggestions: [{ ...first[0] }], reviewId: 'r1', lang: 'vi' })
    expect(el.querySelector<HTMLInputElement>('input[type="checkbox"]')!.checked).toBe(true)
    // Distinct review id with identical content: fresh review.
    render({ suggestions: first, reviewId: 'r2', lang: 'vi' })
    const checkbox2 = el.querySelector<HTMLInputElement>('input[type="checkbox"]')!
    const apply2 = [...el.querySelectorAll('button')].at(-1)!
    expect(checkbox2.checked).toBe(false)
    expect(apply2.disabled).toBe(true)
  })

  it('dismissal does not cross the review boundary either', () => {
    const el = render({ suggestions: first, reviewId: 'r1', lang: 'en' })
    const dismissBtn = [...el.querySelectorAll('article button')][0] as HTMLButtonElement
    act(() => dismissBtn.click())
    expect(el.textContent).toContain('Dismissed')
    render({ suggestions: second, reviewId: 'r2', lang: 'en' })
    expect(el.textContent).not.toContain('Dismissed')
    expect(el.querySelector<HTMLInputElement>('input[type="checkbox"]')!.checked).toBe(false)
  })
})
