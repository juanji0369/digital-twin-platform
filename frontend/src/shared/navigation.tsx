import { Link, useRouter } from '@tanstack/react-router'
import { useState } from 'react'
import { api, messageFor } from '@/monitoring/api'
import { useSession } from './session'

export function Navigation() {
  const { username } = useSession()
  const router = useRouter()
  const [error, setError] = useState('')
  const logout = async () => {
    try {
      if (
        document.querySelector('[data-unsaved="true"]') &&
        !window.confirm('退出会丢弃未保存的修改，确认退出？')
      )
        return
      await api('/management/logout', { method: 'POST' })
      await router.navigate({
        to: '/login',
        replace: true,
        ignoreBlocker: true,
      })
    } catch (err) {
      setError(messageFor(err))
    }
  }
  return (
    <header className="border-b border-[var(--line)] bg-[var(--paper)]">
      <div className="mx-auto flex max-w-[1600px] flex-wrap items-center gap-x-6 gap-y-2 px-4 py-3 sm:px-7">
        <Link to="/dashboard" className="font-semibold text-[var(--ink)]">
          工业监控
        </Link>
        <nav aria-label="主导航" className="flex gap-1 text-sm">
          <Link to="/dashboard" className="nav-link">
            大屏
          </Link>
          <Link to="/management/gateways" className="nav-link">
            管理
          </Link>
        </nav>
        <span className="ml-auto text-sm text-[var(--muted)]">{username}</span>
        <button className="ghost" onClick={() => void logout()}>
          退出
        </button>
        {error && (
          <p role="alert" className="notice bad">
            {error}
          </p>
        )}
      </div>
    </header>
  )
}
