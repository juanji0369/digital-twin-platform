import { memo, useMemo } from 'react'
import { defineChart, dot, lineY } from '@tanstack/charts'
import { Chart } from '@tanstack/charts/react'
import { scaleLinear } from '@tanstack/charts/scales/linear'
import type { Sample } from '@/types/api'

const timeLabel = new Intl.DateTimeFormat('zh-CN', {
  month: 'numeric',
  day: 'numeric',
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
})

export const TrendChart = memo(function TrendChart({
  samples,
  variant = 'history',
}: {
  samples: readonly Sample[]
  variant?: 'history' | 'live' | 'sparkline'
}) {
  const compact = variant === 'sparkline'
  const live = variant === 'live'
  const definition = useMemo(() => {
    // 采集失败形成断点，数值 0 正常参与绘图。
    const data = samples.map(({ timestamp, value }) => ({
      timestamp,
      value: value ?? null,
    }))
    const stroke = variant === 'history' ? '#00695f' : '#61dfcc'
    return defineChart({
      theme: { foreground: 'var(--muted)', grid: 'var(--line)' },
      marks: [
        lineY(data, {
          x: 'timestamp',
          y: 'value',
          stroke,
          strokeWidth: 2,
        }),
        ...(data.filter((point) => point.value !== null).length === 1
          ? [dot(data, { x: 'timestamp', y: 'value', fill: stroke, r: 3 })]
          : []),
      ],
      scales: {
        x: {
          scale: scaleLinear,
          axis: compact
            ? false
            : { ticks: { format: (value: number) => timeLabel.format(value) } },
        },
        y: {
          scale: scaleLinear,
          axis: compact ? false : {},
          grid: !compact,
          nice: true,
        },
      },
    })
  }, [samples, compact, variant])
  if (!samples.some((sample) => sample.value !== undefined)) {
    return (
      <p className="text-(--muted) p-3 text-xs">
        {variant === 'history'
          ? '所选记录没有有效读数'
          : '等待功能上报有效读数'}
      </p>
    )
  }
  return (
    <Chart
      definition={definition}
      height={compact ? 86 : live ? 190 : 240}
      ariaLabel={variant === 'history' ? '历史趋势' : '实时趋势'}
    />
  )
})
