import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, describe, expect, it } from 'vitest'
import { App } from './App'

beforeEach(() => {
  localStorage.clear()
  document.documentElement.removeAttribute('data-theme')
  window.history.replaceState(null, '', '/')
})

describe('App', () => {
  it('shows the three-column shell at /', () => {
    render(<App />)
    for (const id of ['shell-rail', 'shell-main', 'shell-drawer']) {
      expect(screen.getByTestId(id)).toBeInTheDocument()
    }
  })

  it('routes by the hash, whatever the path is', () => {
    window.history.replaceState(null, '', '/somewhere/else#/')
    render(<App />)
    expect(screen.getByTestId('shell-main')).toBeInTheDocument()
  })

  it('switches the theme from the shell and remembers it', async () => {
    render(<App />)
    await userEvent.click(screen.getByRole('button', { name: '切换到深色' }))
    expect(document.documentElement.getAttribute('data-theme')).toBe('dark')
    expect(localStorage.getItem('theme')).toBe('dark')
    await userEvent.click(await screen.findByRole('button', { name: '切换到浅色' }))
    expect(document.documentElement.getAttribute('data-theme')).toBe('light')
  })
})
