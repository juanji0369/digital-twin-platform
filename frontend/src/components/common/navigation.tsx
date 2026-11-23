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
    <header className="border-b border-(--line) bg-(--paper) px-[clamp(1.5rem,3vw,2.625rem)]">
      <div className="flex min-h-[65px] items-center justify-between gap-4 py-2">
        <ButtonLink to="/dashboard">
          <Icon name="grid" size={16} />
          监控大屏
        </ButtonLink>
        <div className="flex min-w-0 items-center gap-3.5 text-sm wrap-anywhere">
          <span className="text-(--muted)" translate="no">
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
