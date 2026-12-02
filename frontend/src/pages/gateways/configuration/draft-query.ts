import {
  queryOptions,
  useMutation,
  useQueryClient,
} from '@tanstack/react-query'
import { api, pathFor } from '@/lib/api'
import type { Configuration, ConfigView, DraftView } from '@/types/api'

import { communicationId, requestForSave } from './protocol'

type DraftCommand =
  { type: 'save'; config: Configuration } | { type: 'publish' | 'discard' }

export function publishedQuery(gateway: string) {
  return queryOptions({
    queryKey: ['gateway', gateway, 'published'],
    queryFn: ({ signal }) =>
      api<ConfigView>(pathFor(gateway) + '/config', { signal }),
  })
}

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
      if (command.type === 'save') {
        await api(path + '/draft', {
          method: 'PUT',
          body: JSON.stringify({
            ...command.config,
            devices: command.config.devices.map((device) => ({
              ...device,
              communication: device.communication.map((channel) => ({
                ...channel,
                id: communicationId(channel),
                requests:
                  channel.protocol === 'TCP_CLIENT'
                    ? channel.requests?.map(requestForSave)
                    : channel.requests,
              })),
            })),
          }),
        })
      } else if (command.type === 'discard') {
        const draft = await api<DraftView>(path + '/draft', {
          method: 'DELETE',
        })
        client.setQueryData(queryKey, draft)
        return draft
      } else {
        await api(path + '/publish', { method: 'POST' })
        await client.invalidateQueries({
          queryKey: publishedQuery(gateway).queryKey,
        })
      }
      const draft = await api<DraftView>(path + '/draft')
      client.setQueryData(queryKey, draft)
      return draft
    },
  })
}
