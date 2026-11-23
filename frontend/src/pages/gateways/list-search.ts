import { pageSizeOptions } from '@/lib/pagination'

export const defaultGatewayPageSize = 20

export interface GatewayListSearch {
  q?: string
  page?: number
  pageSize?: number
}

export function gatewayListSearch(
  search: Record<string, unknown>,
): GatewayListSearch {
  return {
    q:
      typeof search.q === 'string'
        ? search.q || undefined
        : typeof search.q === 'number' || typeof search.q === 'boolean'
          ? String(search.q)
          : undefined,
    page:
      typeof search.page === 'number' &&
      Number.isSafeInteger(search.page) &&
      search.page > 1
        ? search.page
        : undefined,
    pageSize:
      typeof search.pageSize === 'number' &&
      search.pageSize !== defaultGatewayPageSize &&
      pageSizeOptions.includes(search.pageSize)
        ? search.pageSize
        : undefined,
  }
}
