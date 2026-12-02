import {
  Alert,
  Button,
  EmptyState,
  FieldLabel,
  Input,
  Select,
  Label,
  Panel,
} from '@/components/ui'
import { useQuery } from '@tanstack/react-query'
import { useEffect, useRef, useState } from 'react'
import { useForm, useStore } from '@tanstack/react-form'
import { api, messageFor, pathFor } from '@/lib/api'
import type {
  Configuration,
  EventRecord,
  HistoryRecord,
  Page,
  StatusRecord,
} from '@/types/api'
import { PaginatedTable } from '@/components/common/paginated-table'
import {
  eventColumns,
  historyColumns,
  historyRowKey,
  HistoryTrends,
  statusColumns,
  statusRows,
} from './results'
import { Icon } from '@/components/common/icons'

type Kind = 'history' | 'status-history' | 'events'
type RecordQueryProps =
  | { kind: 'events'; gateway?: never; config?: never; active?: never }
  | {
      kind: Exclude<Kind, 'events'>
      gateway: string
      config: Configuration
      active: boolean
    }

const timeRanges = [
  { label: '最近 15 分钟', minutes: 15 },
  { label: '最近 1 小时', minutes: 60 },
  { label: '最近 24 小时', minutes: 1440 },
] as const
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

export function RecordQuery({
  gateway,
  kind,
  config,
  active = true,
}: RecordQueryProps) {
  const types = useQuery({
    queryKey: ['event-types'],
    enabled: kind === 'events',
    queryFn: ({ signal }) =>
      api<{ list: string[] }>('/events/types', { signal }),
  })
  const [result, setResult] = useState<Page<Entry>>()
  const [pageSize, setPageSize] = useState(100)
  const [query, setQuery] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const [rangeError, setRangeError] = useState(false)
  const endInput = useRef<HTMLInputElement>(null)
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
      ?.communication.flatMap((channel) => [
        ...(channel.requests ?? []).flatMap((r) => r.properties),
        ...(channel.subscriptions ?? []),
      ]) ?? []
  const run = async (
    targetPage: number,
    filters?: typeof initialFilters,
    size = pageSize,
  ) => {
    const { from, to, device, point, type } = filters ?? form.state.values
    const min = new Date(from).getTime()
    const max = new Date(to).getTime()
    if (
      filters &&
      (!Number.isFinite(min) || !Number.isFinite(max) || min >= max)
    ) {
      setError('')
      setRangeError(true)
      endInput.current?.focus()
      return
    }
    if (filters && kind === 'history' && !device.trim()) {
      setError('请输入设备 ID。')
      return
    }
    const params = !filters
      ? new URLSearchParams(query)
      : new URLSearchParams({
          from: String(min),
          to: String(max),
        })
    params.set('page', String(targetPage))
    params.set('pageSize', String(size))
    if (filters) {
      if (kind === 'history' && device.trim())
        params.set('deviceId', device.trim())
      for (const id of point
        .split(',')
        .map((value) => value.trim())
        .filter(Boolean)) {
        if (kind === 'history') params.append('propertyId', id)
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
        (kind === 'events' ? '/events' : pathFor(gateway) + '/' + kind) +
          '?' +
          params,
        { signal: request.signal },
      )
      if (request.signal.aborted) return
      if (filters) setQuery(params.toString())
      setResult(page)
      setPageSize(page.pageSize)
    } catch (e) {
      if (!request.signal.aborted) setError(messageFor(e))
    } finally {
      if (ctrl.current === request) {
        ctrl.current = undefined
        setBusy(false)
      }
    }
  }

  function changePage(page: number, size: number) {
    if (!query) setPageSize(size)
    else void run(page, undefined, size)
  }

  const items = result?.list ?? []
  const tableProps = {
    label: `${names[kind]}记录`,
    paginationLabel: `${names[kind]}分页`,
    current: result?.page ?? 1,
    pageSize,
    total: result?.total ?? 0,
    loading: busy,
    onPageChange: changePage,
    empty: (
      <EmptyState>
        <Icon name="history" size={28} />
        <h3 className="font-medium wrap-anywhere">
          {busy
            ? '正在查询…'
            : error
              ? '查询未完成'
              : result
                ? '没有匹配的记录'
                : '等待查询'}
        </h3>
      </EmptyState>
    ),
  }

  return (
    <div className="space-y-4">
      <Panel
        as="form"
        className="space-y-4 p-4"
        onSubmit={(e) => {
          e.preventDefault()
          void form.handleSubmit()
        }}
      >
        <div
          className="flex items-center gap-2"
          role="group"
          aria-label="快捷时间范围"
        >
          <span className="mr-1 text-sm font-medium text-(--muted)">
            时间范围
          </span>
          {timeRanges.map(({ label, minutes }) => (
            <Button
              key={minutes}
              type="button"

              onClick={() => {
                const now = Date.now()
                form.setFieldValue('from', inputDate(now - minutes * 60000))
                form.setFieldValue('to', inputDate(now + 1000))
                setRangeError(false)
              }}
            >
              {label}
            </Button>
          ))}
        </div>
        <div className="grid grid-cols-4 items-start gap-4">
          <form.Field name="from">
            {(field) => (
              <Label>
                <FieldLabel required>开始时间</FieldLabel>
                <Input
                  name="from"
                  type="datetime-local"
                  step="1"
                  required
                  value={field.state.value}
                  onChange={(event) => {
                    setRangeError(false)
                    field.handleChange(event.target.value)
                  }}
                />
              </Label>
            )}
          </form.Field>
          <form.Field name="to">
            {(field) => (
              <Label>
                <FieldLabel required>结束时间</FieldLabel>
                <Input
                  ref={endInput}
                  name="to"
                  type="datetime-local"
                  step="1"
                  required
                  aria-invalid={rangeError || undefined}
                  aria-describedby={
                    rangeError ? `range-error-${kind}` : undefined
                  }
                  value={field.state.value}
                  onChange={(event) => {
                    setRangeError(false)
                    field.handleChange(event.target.value)
                  }}
                />
                {rangeError && (
                  <span
                    id={`range-error-${kind}`}
                    role="alert"
                    className="text-xs text-red-800"
                  >
                    结束时间必须晚于开始时间。
                  </span>
                )}
              </Label>
            )}
          </form.Field>
          {kind === 'history' && (
            <>
              <form.Field name="device">
                {(field) => (
                  <Label>
                    <FieldLabel required>设备 ID</FieldLabel>
                    <Input
                      name="deviceId"
                      autoComplete="off"
                      spellCheck={false}
                      list={`history-devices-${kind}`}
                      required
                      value={field.state.value}
                      placeholder="输入或选择设备…"
                      onChange={(event) => {
                        field.handleChange(event.target.value)
                        form.setFieldValue('point', '')
                      }}
                    />
                  </Label>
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
                  <Label>
                    功能 ID
                    <Input
                      name="propertyId"
                      autoComplete="off"
                      spellCheck={false}
                      list={`history-points-${kind}`}
                      value={field.state.value}
                      placeholder="例如 temp,pressure…"
                      onChange={(event) =>
                        field.handleChange(event.target.value)
                      }
                    />
                  </Label>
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
                <Label>
                  事件类型
                  <Select
                    name="eventType"
                    value={field.state.value}
                    onChange={(event) => field.handleChange(event.target.value)}
                  >
                    <option value="">全部类型</option>
                    {types.data?.list.map((type) => (
                      <option key={type}>{type}</option>
                    ))}
                  </Select>
                </Label>
              )}
            </form.Field>
          )}
        </div>
        <Button variant="primary" disabled={busy} type="submit">
          {busy ? '查询中…' : '查询记录'}
          <Icon name="arrow" size={16} />
        </Button>
      </Panel>
      {types.error && <Alert>{messageFor(types.error)}</Alert>}
      {error && <Alert>{error}</Alert>}
      {kind === 'history' && items.length > 0 && (
        <HistoryTrends items={items as HistoryRecord[]} />
      )}
      <Panel
        as="section"
        className="[&>header]:flex [&>header]:items-center [&>header]:justify-between [&>header]:border-b [&>header]:border-(--line) [&>header]:px-4 [&>header]:py-3"
      >
        <header>
          <h2 className="text-lg font-semibold wrap-anywhere">
            {names[kind]}记录
          </h2>
        </header>
        {kind === 'history' ? (
          <PaginatedTable
            {...tableProps}
            columns={historyColumns}
            dataSource={items as HistoryRecord[]}
            rowKey={historyRowKey}
          />
        ) : kind === 'status-history' ? (
          <PaginatedTable
            {...tableProps}
            columns={statusColumns}
            dataSource={statusRows(items as StatusRecord[])}
          />
        ) : (
          <PaginatedTable
            {...tableProps}
            columns={eventColumns}
            dataSource={items as EventRecord[]}
            rowKey="eventId"
          />
        )}
      </Panel>
    </div>
  )
}
