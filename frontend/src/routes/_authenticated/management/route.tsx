import { Outlet, createFileRoute } from '@tanstack/react-router'
import { Management } from '@/components/common/management-layout'

export const Route = createFileRoute('/_authenticated/management')({
  component: ManagementRoute,
})

function ManagementRoute() {
  return (
    <Management>
      <Outlet />
    </Management>
  )
}
