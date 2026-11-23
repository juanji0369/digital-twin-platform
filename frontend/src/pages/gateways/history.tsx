import { useId, useState } from 'react'
import { TabList } from '@/components/ui'
import { GatewayDetailHeader } from './gateway-detail-header'
import { RecordQuery } from '@/features/records/record-query'
import type { GatewayListSearch } from './list-search'
import type { Configuration } from '@/types/api'

const historyTabs = [
  ['history', '采集历史'],
  ['status-history', '状态变动'],
] as const
type HistoryKind = (typeof historyTabs)[number][0]

export function GatewayHistoryPage({
  gateway,
  config,
  listSearch,
}: {
  gateway: string
  config: Configuration
  listSearch: GatewayListSearch
}) {
  const [kind, select] = useState<HistoryKind>('history')
  const tabId = useId()

  return (
    <article className="space-y-5">
      <GatewayDetailHeader
        title={`${config.name} · 历史`}
        gatewayId={gateway}
        listSearch={listSearch}
      />
      <section className="space-y-4">
        <TabList
          id={tabId}
          label="历史分类"
          tabs={historyTabs}
          selected={kind}
          onSelect={select}
        />
        {historyTabs.map(([id]) => (
          <div
            key={id}
            id={`${tabId}-${id}-panel`}
            role="tabpanel"
            aria-labelledby={`${tabId}-${id}-tab`}
            hidden={kind !== id}
          >
            <RecordQuery
              gateway={gateway}
              kind={id}
              config={config}
              active={kind === id}
            />
          </div>
        ))}
      </section>
    </article>
  )
}
