import {
  queryOptions,
  useMutation,
  useQueryClient,
} from '@tanstack/react-query'
import { api, pathFor } from '@/monitoring/api'
import type { Configuration, ConfigView, DraftView } from '@/monitoring/api'

type DraftCommand =
  | { config: Configuration; publish: boolean }
  | { config?: never; publish: true }
  | { discard: true }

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
      if ('discard' in command) {
        const draft = await api<DraftView>(path + '/draft', {
          method: 'DELETE',
        })
        client.setQueryData(queryKey, draft)
        return draft
      }

      const { config, publish } = command
      if (config) {
        const draft = await api<DraftView>(path + '/draft', {
          method: 'PUT',
          body: JSON.stringify(config),
        })
        // PUT 成功即写入草稿缓存，后续发布失败时服务端仍保留这份草稿。
        client.setQueryData(queryKey, draft)
        if (!publish) return draft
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
