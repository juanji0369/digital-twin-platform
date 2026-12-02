import { createFileRoute } from '@tanstack/react-router'
import { GatewayHistoryPage } from '@/pages/gateways/history'
import { api, pathFor } from '@/lib/api'
import type { ConfigView } from '@/types/api'

export const Route = createFileRoute(
  '/_authenticated/management/gateways/$gatewayId/history',
)({
  loader: ({ params, abortController }) =>
    api<ConfigView>(pathFor(params.gatewayId) + '/config', {
      signal: abortController.signal,
    }),
  component: HistoryRoute,
})

function HistoryRoute() {
  const { gatewayId } = Route.useParams()
  const { config } = Route.useLoaderData()
  const listSearch = Route.useSearch()
  return (
    <GatewayHistoryPage
      key={gatewayId}
      gateway={gatewayId}
      config={config}
      listSearch={listSearch}
    />
  )
}
