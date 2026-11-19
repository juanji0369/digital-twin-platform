import { Link, Outlet, createFileRoute, notFound } from '@tanstack/react-router'
import { api } from '@/monitoring/api'
import type { GatewayInfo } from '@/monitoring/api'

export const Route = createFileRoute(
  '/_authenticated/management/gateways/$gatewayId',
)({
  loader: async ({ params, abortController }) => {
    const gateways = await api<GatewayInfo[]>('/gateways', {
      signal: abortController.signal,
    })
    const item = gateways.find(
      (gateway) => gateway.gatewayId === params.gatewayId,
    )
    if (!item) throw notFound()
    return item
  },
  component: GatewayRoute,
})

function GatewayRoute() {
  const gateway = Route.useLoaderData()
  const params = { gatewayId: gateway.gatewayId }
  return (
    <article className="space-y-5">
      <header className="space-y-2">
        <Link
          to="/management/gateways"
          className="text-sm text-[var(--accent)]"
        >
          返回网关列表
        </Link>
        <h1>{gateway.name}</h1>
        <p className="mono muted text-sm">{gateway.gatewayId}</p>
      </header>
      <nav aria-label="网关管理" className="tabs">
        <Link
          className="nav-link"
          to="/management/gateways/$gatewayId/config"
          params={params}
        >
          配置
        </Link>
        <Link
          className="nav-link"
          to="/management/gateways/$gatewayId/history"
          params={params}
        >
          历史与事件
        </Link>
      </nav>
      <Outlet />
    </article>
  )
}
