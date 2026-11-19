import { createFileRoute, getRouteApi } from '@tanstack/react-router'
import { GatewayList } from '@/monitoring/management/gateway-list'

const management = getRouteApi('/_authenticated/management')

export const Route = createFileRoute('/_authenticated/management/gateways/')({
  component: GatewayListRoute,
})

function GatewayListRoute() {
  return <GatewayList gateways={management.useLoaderData()} />
}
