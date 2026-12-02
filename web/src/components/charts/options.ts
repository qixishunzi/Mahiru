// ECharts option builders shared by dashboard, server, traffic and user pages.
// Only types are imported from echarts so this module stays tiny.
import type { EChartsCoreOption } from 'echarts/core'
import { palettes, type ThemeMode } from '@/theme/palette'
import { formatDateTime } from '@/utils/format'

export interface SeriesInput {
  name: string
  /** [timestamp(ms|ISO), value] pairs */
  data: [number | string, number | null][]
  /** Categorical slot (0-3); colour follows the entity, never its rank. */
  slot?: number
  area?: boolean
  stack?: string
}

function axisCommon(mode: ThemeMode) {
  const p = palettes[mode]
  return {
    axisLine: { lineStyle: { color: p.border } },
    axisTick: { show: false },
    axisLabel: { color: p.text3, fontSize: 11 },
    splitLine: { lineStyle: { color: p.grid } },
  }
}

function tooltipBase(mode: ThemeMode) {
  const p = palettes[mode]
  return {
    trigger: 'axis' as const,
    backgroundColor: p.surface,
    borderColor: p.border,
    borderWidth: 1,
    textStyle: { color: p.text, fontSize: 12 },
    axisPointer: { type: 'line' as const, lineStyle: { color: p.borderStrong } },
    extraCssText: 'box-shadow:none;border-radius:6px;',
  }
}

/** Time series line chart with a crosshair tooltip and one y axis. */
export function timeSeriesOption(
  mode: ThemeMode,
  series: SeriesInput[],
  format: (v: number) => string,
  opts: { legend?: boolean; zoom?: boolean } = {},
): EChartsCoreOption {
  const p = palettes[mode]
  const ax = axisCommon(mode)
  return {
    grid: { left: 8, right: 16, top: opts.legend === false || series.length < 2 ? 16 : 36, bottom: opts.zoom ? 40 : 8, containLabel: true },
    legend:
      opts.legend === false || series.length < 2
        ? undefined
        : { top: 0, right: 8, icon: 'roundRect', itemWidth: 10, itemHeight: 3, textStyle: { color: p.text2, fontSize: 12 } },
    tooltip: {
      ...tooltipBase(mode),
      valueFormatter: (v: unknown) => (typeof v === 'number' ? format(v) : '—'),
      formatter: undefined,
    },
    xAxis: {
      type: 'time',
      ...ax,
      splitLine: { show: false },
      axisLabel: { ...ax.axisLabel, hideOverlap: true },
    },
    yAxis: {
      type: 'value',
      ...ax,
      axisLine: { show: false },
      axisLabel: { ...ax.axisLabel, formatter: (v: number) => format(v) },
    },
    dataZoom: opts.zoom ? [{ type: 'inside' }, { type: 'slider', height: 18, bottom: 6, borderColor: p.border }] : undefined,
    series: series.map((s) => {
      const color = p.series[(s.slot ?? 0) % p.series.length]
      return {
        name: s.name,
        type: 'line',
        data: s.data,
        stack: s.stack,
        showSymbol: false,
        symbolSize: 8,
        smooth: false,
        lineStyle: { width: 2, color },
        itemStyle: { color },
        areaStyle: s.area ? { color, opacity: 0.08 } : undefined,
        emphasis: { focus: 'series' },
      }
    }),
  }
}

export interface BarItem {
  name: string
  value: number
}

/** Horizontal ranking bars (single series, no legend). */
export function rankingOption(mode: ThemeMode, items: BarItem[], format: (v: number) => string, slot = 0): EChartsCoreOption {
  const p = palettes[mode]
  const ax = axisCommon(mode)
  const sorted = [...items].sort((a, b) => a.value - b.value)
  return {
    grid: { left: 8, right: 56, top: 4, bottom: 4, containLabel: true },
    tooltip: {
      ...tooltipBase(mode),
      trigger: 'item',
      valueFormatter: (v: unknown) => (typeof v === 'number' ? format(v) : '—'),
    },
    xAxis: { type: 'value', show: false },
    yAxis: {
      type: 'category',
      data: sorted.map((i) => i.name),
      ...ax,
      axisLine: { show: false },
      axisLabel: { color: p.text2, fontSize: 12, width: 120, overflow: 'truncate' },
    },
    series: [
      {
        type: 'bar',
        data: sorted.map((i) => i.value),
        barMaxWidth: 14,
        itemStyle: { color: p.series[slot], borderRadius: [0, 4, 4, 0] },
        label: { show: true, position: 'right', color: p.text2, fontSize: 11, formatter: (x: { value: number }) => format(x.value) },
      },
    ],
  }
}

/** Converts API points ({ts, …}) into series pairs. */
export function toPairs<T extends { ts: string }>(points: T[] | null | undefined, pick: (p: T) => number): [number, number][] {
  return (points ?? []).map((pt) => [Date.parse(pt.ts), pick(pt)])
}

export function tooltipTime(ts: number): string {
  return formatDateTime(ts, false)
}

/** Trailing n-day average of values (fewer days at the start); 0 days stay in the window. */
export function movingAverage(values: number[], n = 7): number[] {
  return values.map((_, i) => {
    const win = values.slice(Math.max(0, i - n + 1), i + 1)
    return win.reduce((a, b) => a + b, 0) / win.length
  })
}

export interface DayBar {
  /** YYYY-MM-DD */
  date: string
  up: number
  down: number
}

/** Daily traffic: stacked download / upload bars with a dashed trailing 7-day average of the total. */
export function dailyBarsOption(
  mode: ThemeMode,
  days: DayBar[],
  labels: { down: string; up: string; average: string },
  format: (v: number) => string,
): EChartsCoreOption {
  const p = palettes[mode]
  const ax = axisCommon(mode)
  const avg = movingAverage(days.map((d) => d.up + d.down))
  return {
    grid: { left: 8, right: 16, top: 36, bottom: 8, containLabel: true },
    legend: { top: 0, right: 8, icon: 'roundRect', itemWidth: 10, itemHeight: 6, textStyle: { color: p.text2, fontSize: 12 } },
    tooltip: { ...tooltipBase(mode), axisPointer: { type: 'shadow' as const }, valueFormatter: (v: unknown) => (typeof v === 'number' ? format(v) : '—') },
    xAxis: {
      type: 'category',
      data: days.map((d) => d.date.slice(5)),
      ...ax,
      splitLine: { show: false },
      axisLabel: { ...ax.axisLabel, hideOverlap: true },
    },
    yAxis: { type: 'value', ...ax, axisLine: { show: false }, axisLabel: { ...ax.axisLabel, formatter: (v: number) => format(v) } },
    series: [
      { name: labels.down, type: 'bar', stack: 'day', data: days.map((d) => d.down), barMaxWidth: 16, itemStyle: { color: p.series[0] } },
      {
        name: labels.up,
        type: 'bar',
        stack: 'day',
        data: days.map((d) => d.up),
        barMaxWidth: 16,
        itemStyle: { color: p.series[1], borderRadius: [3, 3, 0, 0] },
      },
      {
        name: labels.average,
        type: 'line',
        data: avg,
        showSymbol: false,
        smooth: true,
        lineStyle: { width: 1.5, type: 'dashed', color: p.text2 },
        itemStyle: { color: p.text2 },
      },
    ],
  }
}

export interface StackSeries {
  name: string
  data: number[]
  color: string
}

/** Stacked daily bars (one stack per day); the last day may still be counting. */
export function stackedBarsOption(mode: ThemeMode, days: string[], series: StackSeries[], format: (v: number) => string): EChartsCoreOption {
  const p = palettes[mode]
  const ax = axisCommon(mode)
  return {
    grid: { left: 8, right: 12, top: 36, bottom: 8, containLabel: true },
    legend: { top: 0, left: 0, icon: 'roundRect', itemWidth: 10, itemHeight: 6, textStyle: { color: p.text2, fontSize: 12 }, type: 'scroll' },
    tooltip: { ...tooltipBase(mode), axisPointer: { type: 'shadow' as const }, valueFormatter: (v: unknown) => (typeof v === 'number' ? format(v) : '—') },
    xAxis: { type: 'category', data: days.map((d) => d.slice(5)), ...ax, splitLine: { show: false }, axisLabel: { ...ax.axisLabel, hideOverlap: true } },
    yAxis: { type: 'value', ...ax, axisLine: { show: false }, axisLabel: { ...ax.axisLabel, formatter: (v: number) => format(v) } },
    series: series.map((s, i) => ({
      name: s.name,
      type: 'bar',
      stack: 'day',
      data: s.data,
      barMaxWidth: 18,
      itemStyle: { color: s.color, borderRadius: i === series.length - 1 ? [3, 3, 0, 0] : 0 },
    })),
  }
}

/** A share of a whole as a ring (legend is drawn by the page). */
export function donutOption(mode: ThemeMode, items: { name: string; value: number; color: string }[], format: (v: number) => string): EChartsCoreOption {
  const p = palettes[mode]
  return {
    tooltip: { ...tooltipBase(mode), trigger: 'item', valueFormatter: (v: unknown) => (typeof v === 'number' ? format(v) : '—') },
    series: [
      {
        type: 'pie',
        radius: ['58%', '86%'],
        avoidLabelOverlap: true,
        label: { show: false },
        itemStyle: { borderColor: p.surface, borderWidth: 2 },
        data: items.filter((i) => i.value > 0).map((i) => ({ name: i.name, value: i.value, itemStyle: { color: i.color } })),
      },
    ],
  }
}
