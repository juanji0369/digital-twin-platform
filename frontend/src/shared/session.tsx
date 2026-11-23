import { createContext, useContext, useEffect } from 'react'
import type { ReactNode } from 'react'
import { useRouter } from '@tanstack/react-router'
import { api, ApiError } from '@/monitoring/api'
import type { Session } from '@/monitoring/api'
import { transport } from '@/monitoring/live'

const SessionContext = createContext<Session | null>(null)

export async function readSession() {
  try {
    return await api<Session>('/management/session')
  } catch (error) {
    if (error instanceof ApiError && error.code === 401) return null
    throw error
  }
}

export function useSession() {
  const session = useContext(SessionContext)
  if (!session) throw new Error('会话不可用')
  return session
}

export function SessionProvider({
  session,
  children,
}: {
  session: Session
  children: ReactNode
}) {
  const router = useRouter()
  useEffect(() => {
    const expired = () => {
      transport.reset()
      void router.navigate({ to: '/login', replace: true, ignoreBlocker: true })
    }
    transport.session(expired)
    window.addEventListener('monitoring:expired', expired)
    return () => {
      transport.session()
      transport.reset()
      window.removeEventListener('monitoring:expired', expired)
    }
  }, [router])
  return (
    <SessionContext.Provider value={session}>
      {children}
    </SessionContext.Provider>
  )
}
