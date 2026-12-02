import { Alert, Button, ButtonLink } from '@/components/ui'
import { useRouter } from '@tanstack/react-router'
import { useState } from 'react'
import { api, messageFor } from '@/lib/api'
import { Icon } from '@/components/common/icons'
import { useSession } from './session-provider'

export function Navigation() {
  const { username } = useSession()
  const router = useRouter()
  const [error, setError] = useState('')
  const [busy, setBusy] = useState(false)
  const logout = async () => {
    try {
      if (
        document.querySelector('[data-unsaved="true"]') &&
        !window.confirm('退出会丢弃未保存的修改，确认退出？')
      )
        return
      setError('')
      setBusy(true)
      await api('/management/logout', { method: 'POST' })
      await router.navigate({
        to: '/login',
        replace: true,
        ignoreBlocker: true,
      })
    } catch (err) {
      setError(messageFor(err))
    } finally {
      setBusy(false)
    }
  }
  return (
    <header className="sticky top-0 z-20 border-b border-(--line) bg-(--paper)/92 px-[clamp(1.25rem,3vw,2.5rem)] backdrop-blur-sm">
      <div className="flex min-h-[60px] items-center justify-between gap-4 py-2">
        <ButtonLink to="/dashboard" variant="secondary">
          <Icon name="grid" size={16} />
          监控大屏
        </ButtonLink>
        <div className="flex min-w-0 items-center gap-3 text-sm wrap-anywhere">
          <span
            className="rounded-full border border-(--line) bg-(--canvas) px-3 py-1 text-xs font-medium text-(--muted)"
            translate="no"
          >
            {username}
          </span>
          <Button variant="ghost" disabled={busy} onClick={() => void logout()}>
            <Icon name="logout" size={16} />
            {busy ? '退出中…' : '退出登录'}
          </Button>
        </div>
      </div>
      {error && <Alert className="mb-3">{error}</Alert>}
    </header>
  )
}
