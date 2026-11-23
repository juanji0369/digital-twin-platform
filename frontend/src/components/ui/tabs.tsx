import type { KeyboardEvent } from 'react'

const styles = {
  line: {
    list: 'flex flex-wrap gap-1 border-b border-(--line) pb-2',
    tab: 'min-h-10 cursor-pointer rounded-md px-3 py-2 text-sm hover:bg-(--canvas) aria-selected:bg-(--accent-soft) aria-selected:text-(--accent)',
  },
  segmented: {
    list: 'flex gap-1 rounded-lg border border-(--line) bg-slate-200/55 p-1',
    tab: 'min-h-10 min-w-18 cursor-pointer rounded-md px-3 text-sm font-medium text-(--muted) hover:bg-(--paper) hover:text-(--ink) aria-selected:bg-(--paper) aria-selected:text-(--accent) aria-selected:shadow-sm',
  },
}

export function TabList<TTab extends string>({
  id,
  label,
  tabs,
  selected,
  onSelect,
  variant = 'line',
}: {
  id: string
  label: string
  tabs: ReadonlyArray<readonly [TTab, string]>
  selected: TTab
  onSelect: (value: TTab) => void
  variant?: keyof typeof styles
}) {
  function moveTab(event: KeyboardEvent<HTMLButtonElement>, index: number) {
    const count = tabs.length
    let target: number
    switch (event.key) {
      case 'ArrowLeft':
        target = (index + count - 1) % count
        break
      case 'ArrowRight':
        target = (index + 1) % count
        break
      case 'Home':
        target = 0
        break
      case 'End':
        target = count - 1
        break
      default:
        return
    }
    event.preventDefault()
    const [value] = tabs[target]
    onSelect(value)
    document.getElementById(`${id}-${value}-tab`)?.focus()
  }

  return (
    <div className={styles[variant].list} role="tablist" aria-label={label}>
      {tabs.map(([value, name], index) => (
        <button
          key={value}
          id={`${id}-${value}-tab`}
          type="button"
          role="tab"
          aria-selected={selected === value}
          aria-controls={`${id}-${value}-panel`}
          tabIndex={selected === value ? 0 : -1}
          onClick={() => onSelect(value)}
          onKeyDown={(event) => moveTab(event, index)}
          className={styles[variant].tab}
        >
          {name}
        </button>
      ))}
    </div>
  )
}
