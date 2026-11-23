import { Link } from '@tanstack/react-router'
import { useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { api, messageFor, stateName } from '@/monitoring/api'
import type { Page } from '@/monitoring/api'
import type { GatewayRow } from '@/monitoring/dashboard/feed'
import { GatewayLogs } from './gateway-logs'
import { GatewayDialog } from './gateway-dialog'
import type { GatewayAction } from './gateway-dialog'

export function GatewayList() {
  const [action, setAction] = useState<GatewayAction | null>(null)
  const [logs, setLogs] = useState<string | null>(null)
  const [search, setSearch] = useState('')
  const [page, setPage] = useState(1)
  const pageSize = 20
  const query = useQuery({
    queryKey: ['gateways', search, page],
    queryFn: ({ signal }) =>
      api<Page<GatewayRow>>(
        '/gateways?' +
          new URLSearchParams({
            page: String(page),
            pageSize: String(pageSize),
            keyword: search.trim(),
          }),
        { signal },
      ),
  })
  const visible = query.data?.list ?? []
  const refresh = async () => {
    await query.refetch()
  }
  return (
    <section className="space-y-5">
      <header className="flex flex-wrap items-center justify-between gap-3">
        <h1>网关管理</h1>
        <button
          className="primary"
          onClick={() => setAction({ type: 'create' })}
        >
          创建网关
        </button>
      </header>
      <div className="flex flex-wrap items-end gap-3">
        <label>
          搜索网关
          <input
            type="search"
            placeholder="名称或 ID"
            value={search}
            onChange={(event) => {
              setSearch(event.target.value)
              setPage(1)
            }}
          />
        </label>
        <button
          className="secondary"
          disabled={query.isFetching}
          onClick={() => void refresh()}
        >
          {query.isFetching ? '刷新中…' : '刷新状态'}
        </button>
      </div>
      {query.error && (
        <p role="alert" className="notice bad">
          {messageFor(query.error)}
        </p>
      )}
      <div className="surface table-scroll">
        <table>
          <thead>
            <tr>
              <th>网关</th>
              <th>连接状态</th>
              <th>连接数</th>
              <th>设备数</th>
              <th>功能数</th>
              <th>操作</th>
            </tr>
          </thead>
          <tbody>
            {visible.map((item) => {
              const { gatewayId, name, status } = item
              return (
                <tr key={gatewayId}>
                  <td>
                    <strong>{name}</strong>
                    <div className="mono muted text-xs">{gatewayId}</div>
                  </td>
                  <td>{stateName[status.connection]}</td>
                  <td>{status.connection_total}</td>
                  <td>{status.device_total}</td>
                  <td>{status.property_total}</td>
                  <td>
                    <div className="flex flex-wrap items-center gap-2">
                      <Link
                        className="secondary"
                        to="/management/gateways/$gatewayId/config"
                        params={{ gatewayId }}
                      >
                        配置
                      </Link>
                      <Link
                        className="ghost"
                        to="/management/gateways/$gatewayId/history"
                        params={{ gatewayId }}
                      >
                        历史
                      </Link>
                      <button
                        className="ghost"
                        onClick={() => setLogs(gatewayId)}
                      >
                        日志
                      </button>
                      <button
                        className="ghost"
                        onClick={() => setAction({ type: 'rotate', item })}
                      >
                        轮换凭据
                      </button>
                      <button
                        className="danger"
                        onClick={() => setAction({ type: 'delete', item })}
                      >
                        删除
                      </button>
                    </div>
                  </td>
                </tr>
              )
            })}
            {!visible.length && (
              <tr>
                <td colSpan={6} className="muted">
                  {query.isPending
                    ? '正在加载网关…'
                    : search.trim()
                      ? '没有符合搜索条件的网关。'
                      : '本页暂无网关。'}
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
      <div className="flex items-center gap-3">
        <button
          className="secondary"
          disabled={page === 1}
          onClick={() => setPage(page - 1)}
        >
          上一页
        </button>
        <span>
          第 {page} 页 · 共 {query.data?.total ?? 0} 个网关
        </span>
        <button
          className="secondary"
          disabled={page * pageSize >= (query.data?.total ?? 0)}
          onClick={() => setPage(page + 1)}
        >
          下一页
        </button>
      </div>
      {logs && <GatewayLogs gateway={logs} close={() => setLogs(null)} />}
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
