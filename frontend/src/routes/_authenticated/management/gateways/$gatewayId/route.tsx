import { Link, Outlet, createFileRoute } from '@tanstack/react-router'
import { useSuspenseQuery } from '@tanstack/react-query'
import { publishedQuery } from '@/monitoring/configuration/draft-query'

export const Route = createFileRoute(
  '/_authenticated/management/gateways/$gatewayId',
)({
  component: GatewayRoute,
})

function GatewayRoute() {
  const params = Route.useParams()
  const { data } = useSuspenseQuery(publishedQuery(params.gatewayId))
  return (
    <article className="space-y-5">
      <header className="space-y-2">
        <Link
          to="/management/gateways"
          className="text-sm text-[var(--accent)]"
        >
          返回网关列表
        </Link>
        <h1>{data.config.name}</h1>
        <p className="mono muted text-sm">{params.gatewayId}</p>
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
          历史
        </Link>
      </nav>
      <Outlet />
    </article>
  )
}
