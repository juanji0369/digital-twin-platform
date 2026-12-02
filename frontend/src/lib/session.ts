import { api, ApiError } from './api'
import type { Session } from '@/types/api'

export async function readSession() {
  try {
    return await api<Session>('/management/session')
  } catch (error) {
    if (error instanceof ApiError && error.code === 401) return null
    throw error
  }
}
