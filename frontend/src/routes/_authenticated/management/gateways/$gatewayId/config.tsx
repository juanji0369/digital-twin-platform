import { createFileRoute } from '@tanstack/react-router'
import { GatewayConfigurationPage } from '@/pages/gateways/configuration'

export const Route = createFileRoute(
  '/_authenticated/management/gateways/$gatewayId/config',
)({
  component: ConfigRoute,
})

function ConfigRoute() {
  const { gatewayId } = Route.useParams()
  const listSearch = Route.useSearch()
  return (
    <GatewayConfigurationPage
      key={gatewayId}
      gateway={gatewayId}
      listSearch={listSearch}
    />
  )
}
