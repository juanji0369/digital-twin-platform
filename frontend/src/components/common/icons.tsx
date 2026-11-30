import type { ReactNode } from 'react'

const paths: Record<string, ReactNode> = {
  search: <path d="m16 16 4 4M18 11a7 7 0 1 1-14 0 7 7 0 0 1 14 0Z" />,
  plus: <path d="M12 5v14M5 12h14" />,
  more: <path d="M5 12h.01m7 0h.01m7 0h.01" strokeWidth="3" />,
  activity: <path d="M2 12h5l3-7 4 14 3-7h5" />,
  grid: (
    <>
      <rect x="3" y="3" width="7" height="7" rx="1" />
      <rect x="14" y="3" width="7" height="7" rx="1" />
      <rect x="3" y="14" width="7" height="7" rx="1" />
      <rect x="14" y="14" width="7" height="7" rx="1" />
    </>
  ),
  list: (
    <>
      <path d="M8 6h13M8 12h13M8 18h13M3 6h.01M3 12h.01M3 18h.01" />
    </>
  ),
  edit: (
    <>
      <path d="M12 20H4V4h12v5m-2 13 2.5-.5 6-6-2-2-6 6L14 22Z" />
      <path d="M7 8h6m-6 4h5m-5 4h3" />
    </>
  ),
  history: (
    <>
      <path d="M3 12a9 9 0 1 1 2.6 6.4M3 5v7h7" />
      <path d="M12 7v5l3 2" />
    </>
  ),
  refresh: (
    <>
      <path d="M21 12a9 9 0 0 0-15.5-6.3L3 8m0-5v5h5" />
      <path d="M3 12a9 9 0 0 0 15.5 6.3L21 16m0 5v-5h-5" />
    </>
  ),
  cpu: (
    <>
      <rect x="5" y="5" width="14" height="14" rx="2" />
      <rect x="9" y="9" width="6" height="6" rx="1" />
      <path d="M9 2v3m6-3v3M9 19v3m6-3v3M2 9h3m-3 6h3m14-6h3m-3 6h3" />
    </>
  ),
  link: (
    <>
      <path d="M10 14a4 4 0 0 0 6 .5l4-4a4 4 0 0 0-5.6-5.7l-2 2M14 10a4 4 0 0 0-6-.5l-4 4a4 4 0 0 0 5.6 5.7l2-2" />
    </>
  ),
  database: (
    <>
      <ellipse cx="12" cy="5.5" rx="8" ry="3.5" />
      <path d="M4 6v6c0 4.7 16 4.7 16 0V6M4 12v6c0 4.7 16 4.7 16 0v-6" />
    </>
  ),
  arrow: <path d="M4 12h15m-6-6 6 6-6 6" />,
  chevron: <path d="m9 6 6 6-6 6" />,
  code: <path d="m8 7-5 5 5 5m8-10 5 5-5 5m-2-13-4 16" />,
  warning: (
    <>
      <path d="m12 3 10 17H2L12 3Zm0 6v5m0 3h.01" />
    </>
  ),
  logout: (
    <>
      <path d="M12 4H4v16h8m0-8h9m-4-4 4 4-4 4" />
    </>
  ),
  sliders: (
    <>
      <path d="M4 6h16M4 12h16M4 18h16M8 4v4m8 2v4m-6 2v4" />
    </>
  ),
  maximize: (
    <>
      <path d="M15 3h6v6M9 21H3v-6M21 3l-7 7M3 21l7-7" />
    </>
  ),
  minimize: (
    <>
      <path d="M4 14h6v6M20 10h-6V4M14 10l7-7M10 14l-7 7" />
    </>
  ),
  close: <path d="M18 6 6 18M6 6l12 12" />,
  check: <path d="m5 12 5 5L20 7" />,
}
export function Icon({ name, size = 18 }: { name: string; size?: number }) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.65"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      {paths[name]}
    </svg>
  )
}
