import { useEffect, useRef, useState } from 'react'
import { useForm } from '@tanstack/react-form'
import { FieldLabel } from '@/shared/field-label'
import { api, messageFor } from '@/monitoring/api'
import type { GatewayInfo } from '@/monitoring/api'

export type GatewayAction =
  | { type: 'create' }
  | { type: 'rename' | 'rotate' | 'delete'; item: GatewayInfo }

export function GatewayDialog({
  action,
  close,
  refresh,
}: {
  action: GatewayAction
  close: () => void
  refresh: () => Promise<void>
}) {
  const dialog = useRef<HTMLDialogElement>(null)
  const [token, setToken] = useState('')
  const [error, setError] = useState('')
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
          close()
          return
        }
        const result =
          action.type === 'rename'
            ? await api<{ token?: string }>(path, {
                method: 'PATCH',
                body: JSON.stringify({ name: value.name }),
              })
            : await api<{ token: string }>(
                action.type === 'create' ? '/gateways' : path + '/token',
                {
                  method: 'POST',
                  body:
                    action.type === 'create'
                      ? JSON.stringify(value)
                      : undefined,
                },
              )
        if (result.token) setToken(result.token)
        else close()
        await refresh()
      } catch (err) {
        setError(messageFor(err))
      }
    },
  })
  useEffect(() => {
    dialog.current?.showModal()
  }, [])
  const title =
    action.type === 'create'
      ? '创建网关'
      : action.type === 'rename'
        ? '修改网关名称'
        : action.type === 'delete'
          ? '删除网关'
          : '轮换接入凭据'
  return (
    <dialog
      ref={dialog}
      aria-labelledby="gateway-dialog-title"
      className="surface m-auto w-[min(92vw,32rem)] p-6 backdrop:bg-black/40"
      onCancel={(event) => {
        event.preventDefault()
        if (!form.state.isSubmitting) close()
      }}
    >
      <form
        className="space-y-4"
        onSubmit={(event) => {
          event.preventDefault()
          if (!token && !form.state.isSubmitting) void form.handleSubmit()
        }}
      >
        <h2 id="gateway-dialog-title">{title}</h2>
        {token ? (
          <label>
            接入凭据仅显示一次，请保存到 Gateway 的 GATEWAY_TOKEN。
            <input
              readOnly
              className="mono"
              value={token}
              onFocus={(event) => event.target.select()}
            />
          </label>
        ) : action.type === 'delete' ? (
          <p>
            确定删除 <strong>{action.item.name}</strong>（
            <code>{action.item.gatewayId}</code>
            ）？App 中的草稿和已发布配置将被删除，接入凭据立即失效。Gateway
            本地数据仍保留。
          </p>
        ) : action.type === 'rotate' ? (
          <p className="muted">
            轮换后，{action.item.name} 的现有连接会断开。请更新 Gateway
            的接入凭据并重启进程。
          </p>
        ) : (
          <>
            {action.type === 'create' && (
              <form.Field name="gatewayId">
                {(field) => (
                  <label>
                    <FieldLabel required>网关 ID</FieldLabel>
                    <input
                      required
                      pattern={String.raw`[A-Za-z0-9][A-Za-z0-9_\-]{0,63}`}
                      value={field.state.value}
                      onChange={(event) =>
                        field.handleChange(event.target.value)
                      }
                    />
                  </label>
                )}
              </form.Field>
            )}
            <form.Field name="name">
              {(field) => (
                <label>
                  <FieldLabel required>名称</FieldLabel>
                  <input
                    required
                    maxLength={100}
                    value={field.state.value}
                    onChange={(event) => field.handleChange(event.target.value)}
                  />
                </label>
              )}
            </form.Field>
          </>
        )}
        {error && (
          <p role="alert" className="notice bad">
            {error}
          </p>
        )}
        <form.Subscribe selector={(state) => state.isSubmitting}>
          {(busy) => (
            <footer className="flex justify-end gap-2">
              <button
                className={token ? 'primary' : 'secondary'}
                type="button"
                onClick={close}
                disabled={busy}
              >
                {token ? '完成' : '取消'}
              </button>
              {!token && (
                <button
                  className={action.type === 'delete' ? 'danger' : 'primary'}
                  type="submit"
                  disabled={busy}
                >
                  {action.type === 'rename' ? '保存' : title}
                </button>
              )}
            </footer>
          )}
        </form.Subscribe>
      </form>
    </dialog>
  )
}
