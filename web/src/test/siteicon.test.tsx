import { fireEvent, render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { SiteIcon } from '../sections/SiteIcon'

describe('site icons', () => {
  it('loads the cached icon from the scoped API and keeps it decorative', () => {
    const { container } = render(<SiteIcon src="/api/v1/bookmarks/7/icon?share=3" url="https://Example.com/a?secret=1" />)
    const img = container.querySelector('img.bm-icon') as HTMLImageElement
    expect(img).not.toBeNull()
    expect(img.getAttribute('src')).toBe('/api/v1/bookmarks/7/icon?share=3&h=example.com')
    expect(img.getAttribute('alt')).toBe('')
    expect(img.getAttribute('aria-hidden')).toBe('true')
    expect(img.getAttribute('src')).not.toContain('secret')
  })

  it('falls back to a letter badge when no icon is cached', () => {
    const { container } = render(<SiteIcon src="/api/v1/bookmarks/7/icon" url="https://www.wikipedia.org/" />)
    fireEvent.error(container.querySelector('img.bm-icon')!)
    const badge = screen.getByTestId('site-icon-fallback')
    expect(badge.textContent).toBe('W')
    expect(badge.getAttribute('aria-hidden')).toBe('true')
  })

  it('never requests an icon for non-web URLs', () => {
    const { container } = render(<SiteIcon src="/api/v1/bookmarks/7/icon" url="javascript:alert(1)" />)
    expect(container.querySelector('img')).toBeNull()
    expect(screen.getByTestId('site-icon-fallback').textContent).toBe('•')
  })
})
