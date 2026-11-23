import type { GatewayListSearch } from './list-search'
import { MonoText } from '@/components/ui'
import { Link } from '@tanstack/react-router'
import type { ReactNode } from 'react'
import { Icon } from '@/components/common/icons'

export function GatewayDetailHeader({
  title,
  gatewayId,
  listSearch,
  actions,
}: {
  title: string
  gatewayId: string
  listSearch: GatewayListSearch
  actions?: ReactNode
}) {
  return (
    <header className="space-y-2">
      <Link
        to="/management/gateways"
        search={listSearch}
        className="inline-flex min-h-8 items-center gap-2 rounded-sm text-sm font-medium text-(--muted) hover:text-(--accent)"
      >
        <span className="rotate-180">
          <Icon name="arrow" size={15} />
        </span>
        返回网关列表
      </Link>
      <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-3">
        <div className="min-w-0">
          <h1 className="text-3xl leading-tight font-semibold tracking-tight wrap-anywhere">
            {title}
          </h1>
          <MonoText
            as="p"
            className="mt-1 text-sm wrap-anywhere text-(--muted)"
            translate="no"
          >
            {gatewayId}
          </MonoText>
        </div>
        {actions}
      </div>
    </header>
  )
}
