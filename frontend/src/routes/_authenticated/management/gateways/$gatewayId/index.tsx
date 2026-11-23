import { createFileRoute, redirect } from '@tanstack/react-router'

export const Route = createFileRoute(
  '/_authenticated/management/gateways/$gatewayId/',
)({
  beforeLoad: ({ params, search }) => {
    throw redirect({
      to: '/management/gateways/$gatewayId/config',
      params,
      search,
    })
  },
})
