import { QueryClientProvider } from '@tanstack/react-query'
import { RouterProvider } from '@tanstack/react-router'
import { Toaster } from 'sonner'
import { TooltipProvider } from '@/components/ui/Tooltip'
import { onUnauthorized } from '@/lib/api'
import { keys } from '@/lib/queries'
import { queryClient } from './queryClient'
import { router } from './router'

// A 401 anywhere means the session ended: drop cached data and go to the login page. The invitation
// page asks who is signed in and expects a 401 from someone who is not (ADR 0043).
onUnauthorized(() => {
  queryClient.removeQueries({ queryKey: keys.me })
  const path = router.state.location.pathname
  if (path !== '/login' && !path.startsWith('/invite/')) {
    void router.navigate({ to: '/login', search: { redirect: router.state.location.href } })
  }
})

export function App() {
  return (
    <QueryClientProvider client={queryClient}>
      <TooltipProvider>
        <RouterProvider router={router} />
        <Toaster
          position="bottom-right"
          theme="system"
          toastOptions={{
            classNames: {
              toast: '!bg-surface !border-border !text-fg !shadow-pop !rounded-lg !text-[13px]',
              description: '!text-fg-muted',
              error: '!text-danger',
            },
          }}
        />
      </TooltipProvider>
    </QueryClientProvider>
  )
}
