import { describe, expect, it } from 'vitest'
import { applyAssistSuggestions } from './cvAssist'
import type { CVDocument } from './cvBuilder'
import type { ReviewSuggestion } from './cvAssistReview'

const doc = (): CVDocument => ({
  schema_version: 1,
  basics: { name: 'Synthetic', headline: 'Engineer', email: '', phone: '', location: '', website: '', summary: 'Summary' },
  sections: [{
    id: 'experience', type: 'experience', title: 'Experience', visible: true,
    items: [{ id: 'exp-1', title: 'Engineer', subtitle: '', location: '', start: '', end: '', current: false, url: '', summary: '', bullets: ['Built 3 n8n workflows.'], visible: true }],
  }],
  presentation: { template: 'classic', font: 'sans', font_size: 10.5, spacing: 1.45, margin: 16, accent: '#1f5fa8' },
})

const headline = (replacement: string): ReviewSuggestion => ({
  id: 'T1', original: 'Engineer', replacement, reason: 'r', evidence: [],
  target: { kind: 'headline', section_id: '', item_id: '', bullet_index: -1, original_fingerprint: '' },
})

describe('applyAssistSuggestions bounds (e57691d review)', () => {
  it('accepts a 300 code point headline, rejects 301 Unicode characters', () => {
    expect(applyAssistSuggestions(doc(), [headline('ế'.repeat(300))]).basics.headline).toHaveLength(300)
    const before = doc()
    expect(() => applyAssistSuggestions(before, [headline('ế'.repeat(301))])).toThrow(/over 300/)
    expect(before.basics.headline).toBe('Engineer')
  })

  it('rejects combined overflow over 100,000 code points, leaving the draft intact', () => {
    const big = doc()
    big.basics.summary = 'a'.repeat(8000)
    // 13 bullets of 4000 in separate items would exceed item bounds via
    // total only when combined with the summary; use many items.
    big.sections[0].items = Array.from({ length: 24 }, (_, i) => ({
      id: `exp-${i}`, title: '', subtitle: '', location: '', start: '', end: '',
      current: false, url: '', summary: '', bullets: ['b'.repeat(4000)], visible: true,
    }))
    const bullet: ReviewSuggestion = {
      id: 'T2', original: 'b'.repeat(4000), replacement: 'c'.repeat(4000),
      reason: 'r', evidence: [],
      target: { kind: 'bullet', section_id: 'experience', item_id: 'exp-0', bullet_index: 0, original_fingerprint: '' },
    }
    // Total already 8000 + 24*4000 = 104,000 > 100,000: batch rejected.
    expect(() => applyAssistSuggestions(big, [bullet])).toThrow(/over 100000/)
    expect(big.sections[0].items[0].bullets[0]).toBe('b'.repeat(4000))
  })

  it('rejects user-edited wording over the bullet bound', () => {
    const edited: ReviewSuggestion = {
      id: 'T3', original: 'Built 3 n8n workflows.', replacement: 'x'.repeat(4001),
      reason: 'r', evidence: [],
      target: { kind: 'bullet', section_id: 'experience', item_id: 'exp-1', bullet_index: 0, original_fingerprint: '' },
    }
    expect(() => applyAssistSuggestions(doc(), [edited])).toThrow(/over 4000/)
  })
})
