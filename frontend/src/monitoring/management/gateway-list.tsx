import { Link, useRouter } from '@tanstack/react-router'
import { useState } from 'react'
import { dateTime, messageFor, stateName } from '@/monitoring/api'
import type { GatewayInfo } from '@/monitoring/api'
import { GatewayDialog } from './gateway-dialog'
import type { GatewayAction } from './gateway-dialog'

export function GatewayList({ gateways }: { gateways: GatewayInfo[] }) {
  const router = useRouter()
  const [action, setAction] = useState<GatewayAction | null>(null)
  const [search, setSearch] = useState('')
  const [refreshing, setRefreshing] = useState(false)
  const [refreshError, setRefreshError] = useState('')
  const term = search.trim().toLowerCase()
  const visible = gateways.filter((item) =>
    [item.name, item.gatewayId].some((value) =>
      value.toLowerCase().includes(term),
    ),
  )
  const refresh = async () => {
    setRefreshing(true)
    setRefreshError('')
    try {
      await router.invalidate({ sync: true })
    } catch (error) {
      setRefreshError(messageFor(error))
    } finally {
      setRefreshing(false)
    }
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
            onChange={(event) => setSearch(event.target.value)}
          />
        </label>
        <button
          className="secondary"
          disabled={refreshing}
          onClick={() => void refresh()}
        >
          {refreshing ? '刷新中…' : '刷新状态'}
        </button>
      </div>
      {refreshError && (
        <p role="alert" className="notice bad">
          {refreshError}
        </p>
      )}
      <div className="surface table-scroll">
        <table>
          <thead>
            <tr>
              <th>网关</th>
              <th>连接状态</th>
              <th>发布版本</th>
              <th>设备数</th>
              <th>最近状态上报</th>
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
                  <td>{status.version}</td>
                  <td>{status.deviceTotal}</td>
                  <td>{dateTime(status.runtime?.timestamp ?? 0)}</td>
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
                        历史与事件
                      </Link>
                      <button
                        className="ghost"
                        onClick={() => setAction({ type: 'rename', item })}
                      >
                        改名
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
                  {gateways.length
                    ? '没有符合搜索条件的网关。'
                    : '暂无网关。创建网关以获取接入凭据。'}
                </td>
              </tr>
            )}
          </tbody>
        </table>
      </div>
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
