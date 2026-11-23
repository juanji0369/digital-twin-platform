import {
  Alert,
  Button,
  Dialog,
  FieldLabel,
  Input,
  Label,
} from '@/components/ui'
import type { DialogHandle } from '@/components/ui'
import { useRef, useState } from 'react'
import { useForm } from '@tanstack/react-form'
import { api, ApiError, messageFor } from '@/lib/api'
import type { GatewaySummary } from '@/types/api'

export type GatewayAction =
  { type: 'create' } | { type: 'rotate' | 'delete'; item: GatewaySummary }

export function GatewayDialog({
  action,
  close,
  refresh,
}: {
  action: GatewayAction
  close: () => void
  refresh: () => Promise<void>
}) {
  const dialog = useRef<DialogHandle>(null)
  const gatewayInput = useRef<HTMLInputElement>(null)
  const tokenInput = useRef<HTMLInputElement>(null)
  const finish = () => dialog.current?.close()
  const [credentials, setCredentials] = useState<{
    gatewayId: string
    token: string
  }>()
  const [copyStatus, setCopyStatus] = useState('')
  const [error, setError] = useState('')
  const [stale, setStale] = useState(false)
  const form = useForm({
    defaultValues: {
      gatewayId: action.type === 'create' ? '' : action.item.gatewayId,
      name: action.type === 'create' ? '' : action.item.name,
    },
    onSubmit: async ({ value }) => {
      setError('')
      try {
        const path = '/gateways/' + encodeURIComponent(value.gatewayId)
        if (action.type === 'delete') {
          await api(path, { method: 'DELETE' })
          await refresh()
          finish()
          return
        }
        const result = await api<{ token: string }>(
          action.type === 'create' ? '/gateways' : path + '/token',
          {
            method: 'POST',
            body: action.type === 'create' ? JSON.stringify(value) : undefined,
          },
        )
        if (result.token)
          setCredentials({ gatewayId: value.gatewayId, token: result.token })
        else finish()
        await refresh()
      } catch (err) {
        setError(messageFor(err))
        setStale(
          action.type !== 'create' &&
            err instanceof ApiError &&
            (err.code === 404 || err.code === 409),
        )
      }
    },
  })
  const copy = async (input: HTMLInputElement | null, label: string) => {
    if (!input) return
    try {
      await navigator.clipboard.writeText(input.value)
      setCopyStatus(`${label}已复制`)
    } catch {
      input.focus()
      input.select()
      setCopyStatus(`已选中${label}，请手动复制`)
    }
  }
  const title =
    action.type === 'create'
      ? '创建网关'
      : action.type === 'delete'
        ? '删除网关'
        : '轮换接入凭据'
  return (
    <Dialog
      ref={dialog}
      autoOpen
      aria-labelledby="gateway-dialog-title"
      size="md"
      backdrop="soft"
      className="p-6"
      onClose={close}
      onCancel={(event) => {
        event.preventDefault()
        if (!form.state.isSubmitting) finish()
      }}
    >
      <form
        className="space-y-4"
        onSubmit={(event) => {
          event.preventDefault()
          if (!credentials && !stale && !form.state.isSubmitting)
            void form.handleSubmit()
        }}
      >
        <h2 id="gateway-dialog-title" className="text-lg font-semibold">
          {credentials ? '接入凭据已签发' : title}
        </h2>
        {credentials ? (
          <div className="space-y-3">
            <Alert tone="info">接入凭据仅显示一次，请复制后保存。</Alert>
            <div className="grid grid-cols-[minmax(0,1fr)_auto] items-end gap-2">
              <Label>
                网关 ID{' '}
                <code className="text-xs text-(--muted)">GATEWAY_ID</code>
                <Input
                  ref={gatewayInput}
                  monospace
                  value={credentials.gatewayId}
                  readOnly
                />
              </Label>
              <Button
                type="button"

                onClick={() => void copy(gatewayInput.current, '网关 ID')}
              >
                复制网关 ID
              </Button>
            </div>
            <Label>
              接入凭据
              <Input
                ref={tokenInput}
                readOnly
                monospace
                value={credentials.token}
                onFocus={(event) => event.target.select()}
              />
            </Label>
            <div className="flex items-center gap-2">
              <Button
                type="button"
                onClick={() => void copy(tokenInput.current, '接入凭据')}
              >
                复制接入凭据
              </Button>
              <span className="text-(--muted) text-sm" role="status">
                {copyStatus}
              </span>
            </div>
          </div>
        ) : action.type === 'delete' ? (
          <p>
            确定删除 <strong>{action.item.name}</strong>（
            <code>{action.item.gatewayId}</code>
            ）？App 中的草稿和已发布配置将被删除，接入凭据立即失效。Gateway
            本地数据仍保留。
          </p>
        ) : action.type === 'rotate' ? (
          <p className="text-(--muted)">
            轮换后，{action.item.name}（{action.item.gatewayId}
            ）的现有连接会断开。请更新 Gateway 的接入凭据并重启进程。
          </p>
        ) : (
          <>
            <form.Field name="gatewayId">
              {(field) => (
                <Label>
                  <FieldLabel required>网关 ID</FieldLabel>
                  <Input
                    name="gatewayId"
                    autoComplete="off"
                    spellCheck={false}
                    aria-describedby="gateway-id-help"
                    required
                    pattern={String.raw`[A-Za-z0-9][A-Za-z0-9_\-]{0,63}`}
                    value={field.state.value}
                    onChange={(event) => field.handleChange(event.target.value)}
                  />
                  <span id="gateway-id-help" className="text-(--muted) text-xs">
                    以字母或数字开头，可使用字母、数字、下划线和连字符，最多 64
                    个字符。
                  </span>
                </Label>
              )}
            </form.Field>
            <form.Field name="name">
              {(field) => (
                <Label>
                  名称
                  <Input
                    name="name"
                    autoComplete="off"
                    maxLength={100}
                    value={field.state.value}
                    onChange={(event) => field.handleChange(event.target.value)}
                  />
                </Label>
              )}
            </form.Field>
          </>
        )}
        {error && <Alert>{error}</Alert>}
        <form.Subscribe selector={(state) => state.isSubmitting}>
          {(busy) => (
            <footer className="flex justify-end gap-2">
              <Button
                variant={credentials ? 'primary' : 'secondary'}
                type="button"
                onClick={finish}
                disabled={busy}
              >
                {credentials ? '完成' : '取消'}
              </Button>
              {stale && (
                <Button
                  variant="primary"
                  type="button"
                  disabled={busy}
                  onClick={() => {
                    finish()
                    void refresh()
                  }}
                >
                  刷新列表
                </Button>
              )}
              {!credentials && !stale && (
                <Button
                  variant={action.type === 'delete' ? 'danger' : 'primary'}
                  type="submit"
                  disabled={busy}
                >
                  {busy ? `${title}中…` : title}
                </Button>
              )}
            </footer>
          )}
        </form.Subscribe>
      </form>
    </Dialog>
  )
}
