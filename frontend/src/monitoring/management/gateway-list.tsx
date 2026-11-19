import { Link, useRouter } from '@tanstack/react-router'
import { useState } from 'react'
import { dateTime, stateName } from '@/monitoring/api'
import type { GatewayInfo } from '@/monitoring/api'
import { GatewayDialog } from './gateway-dialog'
import type { GatewayAction } from './gateway-dialog'

export function GatewayList({ gateways }: { gateways: GatewayInfo[] }) {
  const router = useRouter()
  const [action, setAction] = useState<GatewayAction | null>(null)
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
            {gateways.map((item) => {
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
            {!gateways.length && (
              <tr>
                <td colSpan={6} className="muted">
                  暂无网关。创建网关以获取接入凭据。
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
          refresh={() => router.invalidate()}
        />
      )}
    </section>
  )
}
