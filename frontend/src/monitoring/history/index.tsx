import { useEffect, useRef, useState } from 'react'
import type { KeyboardEvent } from 'react'
import { useForm, useStore } from '@tanstack/react-form'
import { FieldLabel } from '@/shared/field-label'
import { api, messageFor, pathFor } from '@/monitoring/api'
import type {
  Configuration,
  EventRecord,
  HistoryRecord,
  Page,
  StatusRecord,
} from '@/monitoring/api'
import { EventRows, HistoryRows, HistoryTrends, StatusRows } from './results'
import './history.css'
import { Icon } from '@/monitoring/icons'

type Kind = 'history' | 'status-history' | 'events'
const kinds: Kind[] = ['history', 'status-history', 'events']
const names: Record<Kind, string> = {
  history: '采集历史',
  'status-history': '状态变动',
  events: '业务事件',
}
type Entry = HistoryRecord | StatusRecord | EventRecord
function inputDate(timestamp: number) {
  const date = new Date(timestamp)
  return new Date(timestamp - date.getTimezoneOffset() * 60000)
    .toISOString()
    .slice(0, 19)
}

export function History({
  gateway,
  config,
}: {
  gateway: string
  config?: Configuration
}) {
  const [kind, select] = useState<Kind>('history')
  const moveTab = (event: KeyboardEvent<HTMLButtonElement>, index: number) => {
    const count = kinds.length
    let target: number
    switch (event.key) {
      case 'ArrowLeft':
        target = (index + count - 1) % count
        break
      case 'ArrowRight':
        target = (index + 1) % count
        break
      case 'Home':
        target = 0
        break
      case 'End':
        target = count - 1
        break
      default:
        return
    }
    event.preventDefault()
    const next = kinds[target]
    select(next)
    document.getElementById(`history-tab-${next}`)?.focus()
  }
  return (
    <section className="space-y-4">
      <div className="tabs" role="tablist" aria-label="历史分类">
        {kinds.map((id, index) => (
          <button
            key={id}
            id={`history-tab-${id}`}
            role="tab"
            aria-selected={kind === id}
            aria-controls={`history-panel-${id}`}
            tabIndex={kind === id ? 0 : -1}
            onClick={() => select(id)}
            onKeyDown={(event) => moveTab(event, index)}
          >
            {names[id]}
          </button>
        ))}
      </div>
      {kinds.map((id) => (
        <div
          key={id}
          id={`history-panel-${id}`}
          role="tabpanel"
          aria-labelledby={`history-tab-${id}`}
          hidden={kind !== id}
        >
          <Query
            gateway={gateway}
            kind={id}
            config={config}
            active={kind === id}
          />
        </div>
      ))}
    </section>
  )
}

function Query({
  gateway,
  kind,
  config,
  active,
}: {
  gateway: string
  kind: Kind
  config?: Configuration
  active: boolean
}) {
  const [items, setItems] = useState<Entry[]>([])
  const [pageNumber, setPageNumber] = useState(1)
  const [total, setTotal] = useState(0)
  const [query, setQuery] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [ran, setRan] = useState(false)
  const ctrl = useRef<AbortController | undefined>(undefined)
  useEffect(() => () => ctrl.current?.abort(), [active])
  const [initialFilters] = useState(() => {
    const now = Date.now()
    return {
      from: inputDate(now - 60 * 60 * 1000),
      to: inputDate(now + 60 * 1000),
      device: '',
      point: '',
      type: '',
    }
  })
  const form = useForm({
    defaultValues: initialFilters,
    onSubmit: async ({ value }) => run(1, value),
  })
  const selectedDevice = useStore(form.store, (state) => state.values.device)
  const devices = config?.devices ?? []
  const properties =
    devices
      .find((item) => item.id === selectedDevice)
      ?.communication.flatMap((channel) => channel.properties) ?? []
  const run = async (
    targetPage: number,
    { from, to, device, point, type } = form.state.values,
  ) => {
    const min = new Date(from).getTime()
    const max = new Date(to).getTime()
    if (
      targetPage === 1 &&
      (!Number.isFinite(min) ||
        !Number.isFinite(max) ||
        min >= max ||
        (kind === 'history' && !device.trim()))
    ) {
      setError('请选择有效时间范围，采集历史还需要设备 ID。')
      return
    }
    const params =
      targetPage !== 1
        ? new URLSearchParams(query)
        : new URLSearchParams({
            from: String(min),
            to: String(max),
            pageSize: '100',
          })
    params.set('page', String(targetPage))
    if (targetPage === 1) {
      if (kind !== 'status-history' && device.trim())
        params.set('deviceId', device.trim())
      for (const id of point
        .split(',')
        .map((value) => value.trim())
        .filter(Boolean)) {
        if (kind === 'history') params.append('propertyId', id)
        else if (kind === 'events') {
          params.set('propertyId', id)
          break
        }
      }
      if (kind === 'events' && type) params.set('type', type)
    }
    ctrl.current?.abort()
    const request = new AbortController()
    ctrl.current = request
    setBusy(true)
    setError('')
    try {
      const page = await api<Page<Entry>>(
        pathFor(gateway) + '/' + kind + '?' + params,
        { signal: request.signal },
      )
      if (request.signal.aborted) return
      if (targetPage === 1) setQuery(params.toString())
      setItems(page.list)
      setPageNumber(page.page)
      setTotal(page.total)
      setRan(true)
    } catch (e) {
      if (!request.signal.aborted) setError(messageFor(e))
    } finally {
      if (ctrl.current === request) {
        ctrl.current = undefined
        setBusy(false)
      }
    }
  }

  return (
    <div className="space-y-4">
      <form
        className="surface query-controls"
        onSubmit={(e) => {
          e.preventDefault()
          void form.handleSubmit()
        }}
      >
        <div className="field-grid">
          <form.Field name="from">
            {(field) => (
              <label>
                <FieldLabel required>开始时间</FieldLabel>
                <input
                  type="datetime-local"
                  step="1"
                  required
                  value={field.state.value}
                  onChange={(event) => field.handleChange(event.target.value)}
                />
              </label>
            )}
          </form.Field>
          <form.Field name="to">
            {(field) => (
              <label>
                <FieldLabel required>结束时间</FieldLabel>
                <input
                  type="datetime-local"
                  step="1"
                  required
                  value={field.state.value}
                  onChange={(event) => field.handleChange(event.target.value)}
                />
              </label>
            )}
          </form.Field>
          {kind !== 'status-history' && (
            <>
              <form.Field name="device">
                {(field) => (
                  <label>
                    <FieldLabel required={kind === 'history'}>
                      设备 ID
                    </FieldLabel>
                    <input
                      list={`history-devices-${kind}`}
                      required={kind === 'history'}
                      value={field.state.value}
                      placeholder={
                        kind === 'history' ? '输入或选择设备' : '全部设备'
                      }
                      onChange={(event) => {
                        field.handleChange(event.target.value)
                        form.setFieldValue('point', '')
                      }}
                    />
                  </label>
                )}
              </form.Field>
              <datalist id={`history-devices-${kind}`}>
                {devices.map((item) => (
                  <option key={item.id} value={item.id}>
                    {item.remark}
                  </option>
                ))}
              </datalist>
              <form.Field name="point">
                {(field) => (
                  <label>
                    功能 ID
                    <input
                      list={`history-points-${kind}`}
                      value={field.state.value}
                      placeholder={
                        kind === 'history'
                          ? '全部功能，或用逗号分隔'
                          : '全部功能'
                      }
                      onChange={(event) =>
                        field.handleChange(event.target.value)
                      }
                    />
                  </label>
                )}
              </form.Field>
              <datalist id={`history-points-${kind}`}>
                {properties.map((item) => (
                  <option key={item.id} value={item.id}>
                    {item.remark}
                  </option>
                ))}
              </datalist>
            </>
          )}
          {kind === 'events' && (
            <form.Field name="type">
              {(field) => (
                <label>
                  事件类型
                  <select
                    value={field.state.value}
                    onChange={(event) => field.handleChange(event.target.value)}
                  >
                    <option value="">全部事件</option>
                    <option value="gateway.status">网关状态</option>
                    <option value="app.operation">用户操作</option>
                    <option value="app.error">运行报错</option>
                  </select>
                </label>
              )}
            </form.Field>
          )}
        </div>
        <button className="primary" disabled={busy} type="submit">
          {busy ? '查询中…' : '查询记录'}
          <Icon name="arrow" size={16} />
        </button>
      </form>
      {error && (
        <p className="notice bad" role="alert">
          {error}
        </p>
      )}
      {kind === 'history' && items.length > 0 && (
        <HistoryTrends items={items as HistoryRecord[]} />
      )}
      <section className="surface query-results">
        <header>
          <h2>{names[kind]}记录</h2>
          <span>{items.length} 条</span>
        </header>
        {!items.length ? (
          <div className="empty">
            <Icon name="history" size={28} />
            <h3>{ran ? '没有匹配的记录' : '等待查询'}</h3>
          </div>
        ) : (
          <div className="table-scroll">
            {kind === 'history' ? (
              <HistoryRows items={items as HistoryRecord[]} />
            ) : kind === 'status-history' ? (
              <StatusRows items={items as StatusRecord[]} />
            ) : (
              <EventRows items={items as EventRecord[]} />
            )}
          </div>
        )}
        {total > 100 && (
          <div className="more">
            <button
              className="secondary"
              disabled={busy || pageNumber === 1}
              onClick={() => void run(pageNumber - 1)}
            >
              上一页
            </button>
            <span>
              {pageNumber} / {Math.ceil(total / 100)}
            </span>
            <button
              className="secondary"
              disabled={busy || pageNumber * 100 >= total}
              onClick={() => void run(pageNumber + 1)}
            >
              下一页
            </button>
          </div>
        )}
      </section>
    </div>
  )
}
