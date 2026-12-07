// Operation results. Success and info close by themselves after 3 seconds; an error stays until it is closed.
import { useSyncExternalStore } from 'react'
import { Toaster as Sonner, toast } from 'sonner'
import { getTheme, onThemeChange } from '@/lib/theme'

export const notify = {
  success: (message: string) => toast.success(message, { duration: 3000 }),
  info: (message: string) => toast.info(message, { duration: 3000 }),
  error: (message: string) => toast.error(message, { duration: Infinity, closeButton: true }),
}

export function Toaster() {
  const theme = useSyncExternalStore(onThemeChange, getTheme)
  // sonner needs matchMedia; without it (jsdom, old browsers) nothing is mounted
  if (typeof window.matchMedia !== 'function') return null
  return <Sonner theme={theme === 'dark' ? 'dark' : 'light'} position="bottom-right" />
}
