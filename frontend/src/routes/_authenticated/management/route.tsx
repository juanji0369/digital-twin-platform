import { Outlet, createFileRoute } from '@tanstack/react-router'
import { api } from '@/monitoring/api'
import type { GatewayInfo } from '@/monitoring/api'
import { Management } from '@/monitoring/management/layout'

export const Route = createFileRoute('/_authenticated/management')({
  loader: ({ abortController }) =>
    api<GatewayInfo[]>('/gateways', { signal: abortController.signal }),
  component: ManagementRoute,
})

function ManagementRoute() {
  return (
    <Management>
      <Outlet />
    </Management>
  )
}
