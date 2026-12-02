import { Outlet, createFileRoute, redirect } from '@tanstack/react-router'
import { SessionProvider } from '@/components/common/session-provider'
import { readSession } from '@/lib/session'

export const Route = createFileRoute('/_authenticated')({
  beforeLoad: async ({ location }) => {
    const session = await readSession()
    if (!session)
      throw redirect({ to: '/login', search: { next: location.pathname } })
    return { session }
  },
  component: Authenticated,
})

function Authenticated() {
  const { session } = Route.useRouteContext()
  return (
    <SessionProvider session={session}>
      <Outlet />
    </SessionProvider>
  )
}
