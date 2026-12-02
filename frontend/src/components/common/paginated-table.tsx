import { ConfigProvider, Pagination, Table } from 'antd'
import type { TableProps, ThemeConfig } from 'antd'
import zhCN from 'antd/locale/zh_CN'
import type { ReactNode } from 'react'
import { pageSizeOptions } from '@/lib/pagination'

const tableTheme: ThemeConfig = {
  token: {
    colorPrimary: '#006d62',
    colorLink: '#006d62',
    colorLinkHover: '#00584f',
    colorText: '#0f1e2e',
    colorTextSecondary: '#52677d',
    colorBorderSecondary: '#d6e0ea',
    colorBgContainer: '#ffffff',
    borderRadius: 8,
    fontFamily:
      "'PingFang SC', 'Hiragino Sans GB', 'Microsoft YaHei', 'Inter', system-ui, -apple-system, sans-serif",
  },
  components: {
    Table: {
      cellPaddingInlineSM: 16,
      cellPaddingBlockSM: 11,
      headerBg: '#f5f8fb',
      headerColor: '#52677d',
      rowHoverBg: '#f4f9f8',
      borderColor: '#d6e0ea',
    },
  },
}

type PaginatedTableProps<TRow extends object> = Pick<
  TableProps<TRow>,
  'columns' | 'dataSource' | 'rowKey' | 'scroll'
> & {
  label: string
  paginationLabel: string
  countUnit?: string
  current: number
  pageSize: number
  total: number
  loading?: boolean
  empty: ReactNode
  onPageChange: (page: number, pageSize: number) => void
}

export function PaginatedTable<TRow extends object>({
  label,
  paginationLabel,
  countUnit = '条',
  current,
  pageSize,
  total,
  loading = false,
  empty,
  onPageChange,
  ...table
}: PaginatedTableProps<TRow>) {
  return (
    <ConfigProvider locale={zhCN} theme={tableTheme}>
      <Table<TRow>
        {...table}
        aria-label={label}
        aria-busy={loading}
        className="tabular-nums"
        size="small"
        pagination={false}
        loading={loading}
        locale={{ emptyText: empty }}
      />
      <div className="border-t border-(--line) bg-(--paper) px-4 py-3">
        <Pagination
          aria-label={paginationLabel}
          align="end"
          size="small"
          current={current}
          pageSize={pageSize}
          total={total}
          disabled={loading}
          pageSizeOptions={pageSizeOptions}
          showSizeChanger={{ 'aria-label': '每页条数' }}
          showTotal={(count) => (
            <span role="status" className="text-xs text-(--muted)">
              共 {count} {countUnit}
            </span>
          )}
          onChange={(page, size) =>
            onPageChange(size === pageSize ? page : 1, size)
          }
        />
      </div>
    </ConfigProvider>
  )
}
