import { createFileRoute, redirect } from '@tanstack/react-router'
import { useForm } from '@tanstack/react-form'
import { useState } from 'react'
import { api, messageFor } from '@/monitoring/api'
import { FieldLabel } from '@/shared/field-label'
import { readSession } from '@/shared/session'

export const Route = createFileRoute('/login')({
  validateSearch: (search: Record<string, unknown>): { next?: string } => ({
    // 只恢复本站管理路径，避免登录接口被用作外部跳转。
    next:
      typeof search.next === 'string' &&
      /^\/management(?:\/[A-Za-z0-9_-]+)*\/?$/.test(search.next)
        ? search.next
        : undefined,
  }),
  beforeLoad: async ({ search }) => {
    if (await readSession())
      throw redirect({ href: search.next ?? '/management/gateways' })
  },
  component: Login,
})

function Login() {
  const navigate = Route.useNavigate()
  const { next } = Route.useSearch()
  const [error, setError] = useState('')
  const form = useForm({
    defaultValues: { username: '', password: '' },
    onSubmit: async ({ value }) => {
      setError('')
      try {
        await api('/management/login', {
          method: 'POST',
          body: JSON.stringify(value),
        })
        await navigate({ href: next ?? '/management/gateways', replace: true })
      } catch (err) {
        setError(messageFor(err))
      }
    },
  })

  return (
    <main className="grid min-h-dvh place-items-center p-5">
      <form
        className="surface w-full max-w-sm space-y-5 p-7"
        onSubmit={(event) => {
          event.preventDefault()
          void form.handleSubmit()
        }}
      >
        <header className="space-y-1">
          <h1>登录工业监控</h1>
          <p className="muted">使用 App 预设账号登录。</p>
        </header>
        <form.Field name="username">
          {(field) => (
            <label>
              <FieldLabel required>账号</FieldLabel>
              <input
                autoComplete="username"
                required
                value={field.state.value}
                onChange={(event) => field.handleChange(event.target.value)}
              />
            </label>
          )}
        </form.Field>
        <form.Field name="password">
          {(field) => (
            <label>
              <FieldLabel required>密码</FieldLabel>
              <input
                type="password"
                autoComplete="current-password"
                required
                value={field.state.value}
                onChange={(event) => field.handleChange(event.target.value)}
              />
            </label>
          )}
        </form.Field>
        {error && (
          <p role="alert" className="notice bad">
            {error}
          </p>
        )}
        <form.Subscribe selector={(state) => state.isSubmitting}>
          {(busy) => (
            <button
              className="primary w-full justify-center"
              disabled={busy}
              type="submit"
            >
              登录
            </button>
          )}
        </form.Subscribe>
      </form>
    </main>
  )
}
