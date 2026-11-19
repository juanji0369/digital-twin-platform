import { createFileRoute } from '@tanstack/react-router'
import { History } from '@/monitoring/history'
import { api, pathFor } from '@/monitoring/api'
import type { ConfigView } from '@/monitoring/api'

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
  return <History key={gatewayId} gateway={gatewayId} config={config} />
}
