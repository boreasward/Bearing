// The store of the conversations, provided above the pages.
import { useQueryClient } from '@tanstack/react-query'
import { createContext, createElement, useContext, useState, useSyncExternalStore, type ReactNode } from 'react'
import { ChatStore, type ChatState } from './store'

const Context = createContext<ChatStore | null>(null)

export function ChatStoreProvider({ children }: { children: ReactNode }) {
  const client = useQueryClient()
  const [store] = useState(() => new ChatStore(client))
  return createElement(Context.Provider, { value: store }, children)
}

export function useChatStore(): ChatStore {
  const store = useContext(Context)
  if (!store) throw new Error('ChatStoreProvider is missing')
  return store
}

export function useChatTurn(): [ChatState, ChatStore] {
  const store = useChatStore()
  return [useSyncExternalStore(store.subscribe, store.getState), store]
}
