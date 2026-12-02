import { createFileRoute, redirect } from '@tanstack/react-router'
import { readSession } from '@/lib/session'
import { LoginPage } from '@/pages/login'

export const Route = createFileRoute('/login')({
  validateSearch: (search: Record<string, unknown>): { next?: string } => ({
    // 只恢复本站管理路径，避免登录接口被用作外部跳转。
    next:
      typeof search.next === 'string' &&
      /^\/management(?:\/[A-Za-z0-9_-]+)*\/?$/.test(search.next)
        ? search.next
        : undefined,
  }),
  beforeLoad: async ({ search }) => {
    if (await readSession())
      throw redirect({ href: search.next ?? '/management/gateways' })
  },
  component: LoginRoute,
})

function LoginRoute() {
  const navigate = Route.useNavigate()
  const { next } = Route.useSearch()
  return (
    <LoginPage
      onAuthenticated={() =>
        navigate({ href: next ?? '/management/gateways', replace: true })
      }
    />
  )
}
