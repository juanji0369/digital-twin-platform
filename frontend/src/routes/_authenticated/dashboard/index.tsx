import { createFileRoute } from '@tanstack/react-router'
import { api } from '@/monitoring/api'
import type { GatewayInfo } from '@/monitoring/api'
import { Dashboard } from '@/monitoring/dashboard/dashboard'

export const Route = createFileRoute('/_authenticated/dashboard/')({
  loader: ({ abortController }) =>
    api<GatewayInfo[]>('/gateways', { signal: abortController.signal }),
  component: DashboardRoute,
})

function DashboardRoute() {
  return <Dashboard initialGateways={Route.useLoaderData()} />
}
