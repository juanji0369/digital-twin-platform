import { createFileRoute } from '@tanstack/react-router'
import { api } from '@/monitoring/api'
import type { GatewayInfo } from '@/monitoring/api'
import { GatewayList } from '@/monitoring/management/gateway-list'

export const Route = createFileRoute('/_authenticated/management/gateways/')({
  loader: ({ abortController }) =>
    api<GatewayInfo[]>('/gateways', { signal: abortController.signal }),
  component: GatewayListRoute,
})

function GatewayListRoute() {
  return <GatewayList gateways={Route.useLoaderData()} />
}
