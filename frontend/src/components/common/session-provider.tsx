import { createContext, useContext, useEffect } from 'react'
import type { ReactNode } from 'react'
import { useRouter } from '@tanstack/react-router'
import type { Session } from '@/types/api'

const SessionContext = createContext<Session | null>(null)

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
      void router.navigate({
        to: '/login',
        search: { next: router.state.location.pathname },
        replace: true,
        ignoreBlocker: true,
      })
    }
    window.addEventListener('monitoring:expired', expired)
    return () => {
      window.removeEventListener('monitoring:expired', expired)
    }
  }, [router])
  return (
    <SessionContext.Provider value={session}>
      {children}
    </SessionContext.Provider>
  )
}
