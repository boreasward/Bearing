import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { useState } from 'react'
import { createHashRouter } from 'react-router'
import { RouterProvider } from 'react-router/dom'
import { Shell } from '@/shell/Shell'

// Hash routes keep the address shapes of the current pages, so bookmarks survive the migration.
const routes = [{ path: '/', element: <Shell /> }]

export function App() {
  const [queryClient] = useState(() => new QueryClient())
  const [router] = useState(() => createHashRouter(routes))
  return (
    <QueryClientProvider client={queryClient}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
}
