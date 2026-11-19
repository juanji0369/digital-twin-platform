import { createFileRoute } from '@tanstack/react-router'
import { ConfigurationEditor } from '@/monitoring/configuration/editor'

export const Route = createFileRoute(
  '/_authenticated/management/gateways/$gatewayId/config',
)({
  component: ConfigRoute,
})

function ConfigRoute() {
  const { gatewayId } = Route.useParams()
  return <ConfigurationEditor key={gatewayId} gateway={gatewayId} />
}
