import {
  queryOptions,
  useMutation,
  useQueryClient,
} from '@tanstack/react-query'
import { api, pathFor } from '@/monitoring/api'
import type { Configuration, DraftView } from '@/monitoring/api'

import { communicationId } from './protocol'

type DraftCommand =
  | { type: 'save'; config: Configuration; revision: string }
  | { type: 'publish' | 'discard'; revision: string }
  | { type: 'reload' }

export function draftQuery(gateway: string) {
  return queryOptions({
    queryKey: ['gateway', gateway, 'config', 'draft'],
    queryFn: ({ signal }) =>
      api<DraftView>(pathFor(gateway) + '/config/draft', { signal }),
    // 编辑期间固定初始快照，离开页面后释放缓存，下次打开重新读取。
    staleTime: Infinity,
    gcTime: 0,
    retry: false,
  })
}

export function useSaveDraft(gateway: string) {
  const client = useQueryClient()
  const { queryKey } = draftQuery(gateway)
  const path = pathFor(gateway) + '/config'

  return useMutation({
    networkMode: 'always',
    onMutate: () => client.cancelQueries({ queryKey, exact: true }),
    mutationFn: async (command: DraftCommand) => {
      if (command.type === 'reload') {
        const draft = await api<DraftView>(path + '/draft')
        client.setQueryData(queryKey, draft)
        return draft
      }
      const headers = { 'X-Draft-Revision': command.revision }
      if (command.type === 'discard') {
        const draft = await api<DraftView>(path + '/draft', {
          method: 'DELETE',
          headers,
        })
        client.setQueryData(queryKey, draft)
        return draft
      }

      if (command.type === 'save') {
        const draft = await api<DraftView>(path + '/draft', {
          method: 'PUT',
          body: JSON.stringify({
            ...command.config,
            devices: command.config.devices.map((device) => ({
              ...device,
              communication: device.communication.map((channel) => ({
                ...channel,
                id: communicationId(channel),
              })),
            })),
          }),
          headers,
        })
        client.setQueryData(queryKey, draft)
        return draft
      }

      const published = await api<DraftView>(path + '/publish', {
        method: 'POST',
        headers,
      })
      client.setQueryData(queryKey, published)
      return published
    },
  })
}
