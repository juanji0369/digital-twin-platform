import {
  queryOptions,
  useMutation,
  useQueryClient,
} from '@tanstack/react-query'
import { api, pathFor } from '@/monitoring/api'
import type { Configuration, ConfigView, DraftView } from '@/monitoring/api'

type DraftCommand =
  | { type: 'save'; config: Configuration }
  | { type: 'publish' }
  | { type: 'discard' }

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
      if (command.type === 'discard') {
        const draft = await api<DraftView>(path + '/draft', {
          method: 'DELETE',
        })
        client.setQueryData(queryKey, draft)
        return draft
      }

      if (command.type === 'save') {
        const draft = await api<DraftView>(path + '/draft', {
          method: 'PUT',
          body: JSON.stringify(command.config),
        })
        client.setQueryData(queryKey, draft)
        return draft
      }

      const published = await api<ConfigView>(path + '/publish', {
        method: 'POST',
      })
      const draft = { ...published, hasDraft: true }
      client.setQueryData(queryKey, draft)
      return draft
    },
  })
}
