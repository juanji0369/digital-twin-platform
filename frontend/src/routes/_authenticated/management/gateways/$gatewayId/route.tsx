import { gatewayListSearch } from '@/pages/gateways/list-search'
import { Outlet, createFileRoute } from '@tanstack/react-router'

export const Route = createFileRoute(
  '/_authenticated/management/gateways/$gatewayId',
)({
  validateSearch: gatewayListSearch,
  component: Outlet,
})
