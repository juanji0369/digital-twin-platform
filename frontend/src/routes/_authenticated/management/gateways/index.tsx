import { createFileRoute } from '@tanstack/react-router'
import { gatewayListSearch } from '@/pages/gateways/list-search'
import { GatewaysPage } from '@/pages/gateways'

export const Route = createFileRoute('/_authenticated/management/gateways/')({
  validateSearch: gatewayListSearch,
  component: GatewayListRoute,
})

function GatewayListRoute() {
  const search = Route.useSearch()
  const navigate = Route.useNavigate()

  return (
    <GatewaysPage
      listSearch={search}
      onSearch={(value) => {
        void navigate({
          search: { ...search, q: value || undefined, page: undefined },
          replace: true,
          resetScroll: false,
        })
      }}
      onPage={(page, pageSize) => {
        void navigate({
          search: gatewayListSearch({ ...search, page, pageSize }),
          resetScroll: false,
        })
      }}
    />
  )
}
