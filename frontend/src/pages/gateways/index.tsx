import {
  Alert,
  Button,
  ButtonLink,
  EmptyState,
  MonoText,
  Panel,
  SearchField,
} from '@/components/ui'
import { Link } from '@tanstack/react-router'
import { useId, useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import type { TableColumnsType } from 'antd'
import { PaginatedTable } from '@/components/common/paginated-table'
import { defaultGatewayPageSize } from './list-search'
import type { GatewayListSearch } from './list-search'
import { StatusLabel } from '@/components/common/status-label'
import { api, messageFor } from '@/lib/api'
import type { GatewaySummary, Page } from '@/types/api'
import { Icon } from '@/components/common/icons'
import { GatewayDialog } from './gateway-dialog'
import type { GatewayAction } from './gateway-dialog'

function GatewayActions({
  item,
  listSearch,
  chooseAction,
}: {
  item: GatewaySummary
  listSearch: GatewayListSearch
  chooseAction: (action: GatewayAction) => void
}) {
  const menuId = useId()
  const menu = useRef<HTMLDivElement>(null)
  const trigger = useRef<HTMLButtonElement>(null)
  const { gatewayId, name } = item

  function choose(type: 'rotate' | 'delete') {
    menu.current?.hidePopover()
    trigger.current?.focus()
    chooseAction({ type, item })
  }

  return (
    <div className="flex items-center gap-0.5 whitespace-nowrap [&>a]:px-2 [&>button]:px-2">
      <ButtonLink
        variant="accent"
        to="/management/gateways/$gatewayId/config"
        params={{ gatewayId }}
        search={listSearch}
      >
        配置
      </ButtonLink>
      <ButtonLink
        variant="ghost"
        to="/management/gateways/$gatewayId/history"
        params={{ gatewayId }}
        search={listSearch}
      >
        历史
      </ButtonLink>
      <Button
        variant="ghost"
        ref={trigger}
        popoverTarget={menuId}
        aria-label={`${name}的更多操作`}
      >
        <Icon name="more" size={18} />
      </Button>
      <Panel
        id={menuId}
        ref={menu}
        popover="auto"
        className="inset-auto mx-auto mt-1 min-w-32 p-1 shadow-lg [position-area:bottom_span-left] [position-try-fallbacks:flip-block] [&>button]:flex [&>button]:w-full"
      >
        <Button variant="ghost" onClick={() => choose('rotate')}>
          轮换凭据
        </Button>
        <Button variant="danger" onClick={() => choose('delete')}>
          删除网关
        </Button>
      </Panel>
    </div>
  )
}

export function GatewaysPage({
  listSearch,
  onSearch,
  onPage,
}: {
  listSearch: GatewayListSearch
  onSearch: (value: string) => void
  onPage: (page: number, pageSize: number) => void
}) {
  const [action, setAction] = useState<GatewayAction | null>(null)
  const {
    q: search = '',
    page = 1,
    pageSize = defaultGatewayPageSize,
  } = listSearch
  const keyword = search.trim()
  const searchInput = useRef<HTMLInputElement>(null)
  function clearSearch() {
    onSearch('')
    searchInput.current?.focus()
  }
  const query = useQuery<Page<GatewaySummary>>({
    queryKey: ['gateways', keyword, page, pageSize],
    placeholderData: (previous, previousQuery) =>
      previousQuery?.queryKey[1] === keyword ? previous : undefined,
    queryFn: ({ signal }) =>
      api<Page<GatewaySummary>>(
        '/gateways?' +
          new URLSearchParams({
            page: String(page),
            pageSize: String(pageSize),
            keyword,
          }),
        { signal },
      ),
  })
  const visible = query.isPlaceholderData ? [] : (query.data?.list ?? [])
  const total = query.data?.total ?? 0
  const lastPage = Math.max(1, Math.ceil(total / pageSize))
  const outOfRange = !!query.data && !query.isPlaceholderData && page > lastPage
  const loading = query.isPending || query.isPlaceholderData
  const refresh = async () => {
    const result = await query.refetch()
    if (result.data && !result.data.list.length && page > 1) {
      onPage(Math.max(1, Math.ceil(result.data.total / pageSize)), pageSize)
    }
  }
  const columns: TableColumnsType<GatewaySummary> = [
    {
      title: '网关',
      key: 'gateway',
      render: (_, { gatewayId, name }) => (
        <div className="flex min-w-36 items-center gap-3">
          <span className="grid size-9 shrink-0 place-items-center rounded-md bg-(--accent-soft) text-(--accent)">
            <Icon name="cpu" size={18} />
          </span>
          <div className="min-w-0 max-w-[30ch] wrap-anywhere">
            <Link
              className="font-semibold underline-offset-4 hover:underline"
              to="/management/gateways/$gatewayId/config"
              params={{ gatewayId }}
              search={listSearch}
            >
              {name}
            </Link>
            <MonoText
              as="div"
              className="text-xs text-(--muted)"
              translate="no"
            >
              {gatewayId}
            </MonoText>
          </div>
        </div>
      ),
    },
    {
      title: '连接状态',
      key: 'state',
      width: 112,
      render: (_, { status }) => <StatusLabel state={status.connection} />,
    },
    {
      title: '设备 / 连接 / 功能',
      key: 'scale',
      width: 168,
      render: (_, { status }) => {
        const issues = status.connection_issues + status.property_issues
        return (
          <div className="flex items-center gap-2 text-xs">
            <MonoText className="text-(--ink)">
              {status.device_total} / {status.connection_total} /{' '}
              {status.property_total}
            </MonoText>
            {issues > 0 && (
              <span className="rounded-full bg-amber-500/12 px-1.5 py-0.5 font-medium text-(--warning)">
                异常 {issues}
              </span>
            )}
          </div>
        )
      },
    },
    {
      title: '补传缓存',
      key: 'cache',
      width: 112,
      render: (_, { status }) => (
        <StatusLabel state={status.collection_database} compact />
      ),
    },
    {
      title: '操作',
      key: 'actions',
      width: 216,
      render: (_, item) => (
        <GatewayActions
          item={item}
          listSearch={listSearch}
          chooseAction={setAction}
        />
      ),
    },
  ]
  const emptyText = (
    <EmptyState>
      <Icon name="cpu" size={26} />
      {outOfRange ? (
        <>
          <p>该页暂无网关。</p>
          <Button onClick={() => onPage(lastPage, pageSize)}>
            返回第 {lastPage} 页
          </Button>
        </>
      ) : query.error ? (
        <p>请使用「刷新状态」重试。</p>
      ) : keyword ? (
        <p>没有符合搜索条件的网关。</p>
      ) : (
        <p>暂无网关。创建后可配置设备和采集功能。</p>
      )}
    </EmptyState>
  )
  const onlineOnPage = visible.filter(
    (item) => item.status.connection === 'online',
  ).length
  const issuesOnPage = visible.filter(
    (item) =>
      item.status.connection === 'offline' ||
      item.status.connection_issues > 0 ||
      item.status.property_issues > 0,
  ).length

  return (
    <section className="space-y-5">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <div className="space-y-1">
          <h1 className="text-3xl font-semibold tracking-tight wrap-anywhere">
            网关管理
          </h1>
          <p className="text-sm text-(--muted)">
            共 <MonoText className="font-semibold text-(--ink)">{total}</MonoText>{' '}
            个已登记网关
            {visible.length > 0 && (
              <>
                {' · '}本页在线{' '}
                <MonoText className="font-semibold text-(--good)">
                  {onlineOnPage}
                </MonoText>
                {issuesOnPage > 0 && (
                  <>
                    {' · '}异常告警{' '}
                    <MonoText className="font-semibold text-(--warning)">
                      {issuesOnPage}
                    </MonoText>
                  </>
                )}
              </>
            )}
          </p>
        </div>
        <Button variant="primary" onClick={() => setAction({ type: 'create' })}>
          <Icon name="plus" size={17} />
          创建网关
        </Button>
      </header>
      <Panel>
        <div className="flex items-center gap-2.5 border-b border-(--line) px-4 py-3">
          <SearchField
            className="w-full max-w-[22rem]"
            label="搜索网关"
            icon={<Icon name="search" size={17} />}
            ref={searchInput}
            name="gateway-search"
            autoComplete="off"
            placeholder="搜索网关名称或 ID…"
            value={search}
            onChange={(event) => onSearch(event.target.value)}
          />
          {search && (
            <Button variant="ghost" onClick={clearSearch}>
              清除搜索
            </Button>
          )}
          <Button
            className="ml-auto"
            disabled={query.isFetching}
            onClick={() => void refresh()}
          >
            <Icon name="history" size={16} />
            {query.isFetching ? '刷新中…' : '刷新状态'}
          </Button>
        </div>
        {query.error && (
          <Alert className="m-4">无法加载网关。{messageFor(query.error)}</Alert>
        )}
        <PaginatedTable
          label="网关列表"
          paginationLabel="网关分页"
          countUnit="个网关"
          rowKey="gatewayId"
          columns={columns}
          dataSource={visible}
          scroll={{ x: 720 }}
          loading={loading}
          current={page}
          pageSize={pageSize}
          total={total}
          onPageChange={onPage}
          empty={loading ? <span role="status">正在加载网关…</span> : emptyText}
        />
      </Panel>
      {action && (
        <GatewayDialog
          action={action}
          close={() => setAction(null)}
          refresh={refresh}
        />
      )}
    </section>
  )
}
