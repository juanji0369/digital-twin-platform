import { createFileRoute } from '@tanstack/react-router'
import { GatewayList } from '@/monitoring/management/gateway-list'

export const Route = createFileRoute('/_authenticated/management/gateways/')({
  component: GatewayList,
})
