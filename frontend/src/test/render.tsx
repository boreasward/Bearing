import { QueryClientProvider } from '@tanstack/react-query'
import { render } from '@testing-library/react'
import type { ReactElement, ReactNode } from 'react'
import { createQueryClient } from '@/api/queries'
import { ChatStoreProvider } from '@/features/chat/useChatTurn'

/** Renders with a fresh query client and chat store, as the app does. */
export function renderWithClient(ui: ReactElement) {
  const client = createQueryClient()
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={client}>
      <ChatStoreProvider>{children}</ChatStoreProvider>
    </QueryClientProvider>
  )
  return { client, ...render(ui, { wrapper }) }
}

export function withClient() {
  const client = createQueryClient()
  const wrapper = ({ children }: { children: ReactNode }) => <QueryClientProvider client={client}>{children}</QueryClientProvider>
  return { client, wrapper }
}
