import {
  Alert,
  Brand,
  Button,
  ButtonLink,
  FieldLabel,
  Input,
  Label,
} from '@/components/ui'
import { useForm } from '@tanstack/react-form'
import { useState } from 'react'
import { api, messageFor } from '@/lib/api'
import { Icon } from '@/components/common/icons'

export function LoginPage({
  onAuthenticated,
}: {
  onAuthenticated: () => Promise<void>
}) {
  const [showPassword, setShowPassword] = useState(false)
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
        await onAuthenticated()
      } catch (err) {
        setError(messageFor(err))
      }
    },
  })

  return (
    <main className="grid min-h-dvh grid-cols-1 bg-(--paper) md:grid-cols-[minmax(280px,1fr)_1.65fr]">
      <aside className="flex flex-col items-start justify-between gap-6 border-b border-white/10 bg-(--rail) bg-[radial-gradient(circle_at_1px_1px,rgb(56_232_245/0.08)_1px,transparent_0)] bg-[length:24px_24px] p-[clamp(1.5rem,5vw,4.75rem)] text-[#edf5fc] [--accent:#38e8f5] [--canvas:rgb(255_255_255/0.08)] [--ink:#edf5fc] [--line:rgb(255_255_255/0.16)] [--paper:#162433] [--surface-elevated:#162433] md:border-e md:border-b-0">
        <div className="space-y-3">
          <Brand className="text-lg">
            <Icon name="activity" size={24} />
            工业监控
          </Brand>
          <p className="max-w-xs text-sm leading-relaxed text-[#9fb4c8]">
            网关采集配置、实时遥测与设备历史管理平台
          </p>
        </div>
        <ButtonLink to="/dashboard">
          <Icon name="grid" size={16} />
          查看监控大屏
        </ButtonLink>
      </aside>
      <div className="grid place-items-center px-[clamp(1.5rem,5vw,4rem)] py-8">
        <form
          className="w-full max-w-[25rem] space-y-5 [&_input]:min-h-11"
          onSubmit={(event) => {
            event.preventDefault()
            void form.handleSubmit()
          }}
        >
          <header className="space-y-1">
            <h1 className="text-[clamp(2rem,3.15vw,2.5rem)] leading-tight">
              登录管理端
            </h1>
            <p className="text-(--muted)">使用管理员账号登录。</p>
          </header>
          <form.Field name="username">
            {(field) => (
              <Label>
                <FieldLabel required>账号</FieldLabel>
                <Input
                  name={field.name}
                  spellCheck={false}
                  autoCapitalize="none"
                  autoComplete="username"
                  required
                  value={field.state.value}
                  onChange={(event) => field.handleChange(event.target.value)}
                />
              </Label>
            )}
          </form.Field>
          <form.Field name="password">
            {(field) => (
              <div className="grid gap-1.5">
                <Label htmlFor="login-password">
                  <FieldLabel required>密码</FieldLabel>
                </Label>
                <div className="relative">
                  <Input
                    id="login-password"
                    className="pe-24"
                    name={field.name}
                    type={showPassword ? 'text' : 'password'}
                    spellCheck={false}
                    autoComplete="current-password"
                    required
                    value={field.state.value}
                    onChange={(event) => field.handleChange(event.target.value)}
                  />
                  <Button
                    type="button"
                    variant="ghost"
                    className="absolute inset-y-0.5 end-0.5 min-h-0"
                    aria-controls="login-password"
                    onClick={() => setShowPassword((value) => !value)}
                  >
                    {showPassword ? '隐藏密码' : '显示密码'}
                  </Button>
                </div>
              </div>
            )}
          </form.Field>
          {error && <Alert>{error}</Alert>}
          <form.Subscribe selector={(state) => state.isSubmitting}>
            {(busy) => (
              <Button
                variant="primary"
                className="min-h-11 w-full justify-center"
                disabled={busy}
                type="submit"
              >
                {busy ? '登录中…' : '登录'}
              </Button>
            )}
          </form.Subscribe>
        </form>
      </div>
    </main>
  )
}
