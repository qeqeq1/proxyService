<script setup>
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'

const props = defineProps({
  points: { type: Array, default: () => [] },
  // 需要画的序列。缺省是请求趋势那一组，延时趋势之类的图表自己传。
  series: {
    type: Array,
    default: () => [
      { key: 'requests', label: '请求', color: '#409eff' },
      { key: 'errors', label: '异常', color: '#f56c6c' }
    ]
  },
  // 只在悬停提示里出现的字段，不画线。
  extra: {
    type: Array,
    default: () => [
      { key: 'timeouts', label: '超时' },
      { key: 'flagged', label: '疑似冻结' },
      { key: 'avgMs', label: '平均延时', unit: ' ms' },
      { key: 'maxMs', label: '最大延时', unit: ' ms' }
    ]
  },
  height: { type: Number, default: 170 },
  emptyText: { type: String, default: '这段时间没有请求' }
})

// 多个序列共用纵轴。异常数比请求数小一个量级，用独立刻度会把异常线压到
// 贴着横轴的位置，看不出来波动，所以这里保持同一刻度。
const hidden = ref([])

const width = ref(900)
const container = ref(null)
let observer = null

onMounted(() => {
  if (!container.value || typeof ResizeObserver === 'undefined') return
  // 逐像素跟着容器宽度走。早期版本用固定 viewBox 拉伸，文字会跟着变形，
  // 加刻度就没法看了。
  observer = new ResizeObserver((entries) => {
    const next = entries[0]?.contentRect?.width || 0
    if (next > 0) width.value = next
  })
  observer.observe(container.value)
})

onBeforeUnmount(() => {
  if (observer) observer.disconnect()
})

const count = computed(() => props.points.length)

// 画布内边距：左侧留给纵轴数字，底部留给横轴时刻。
const plot = computed(() => {
  const left = 38
  const right = 10
  const top = 12
  const bottom = 22
  return {
    left,
    right: Math.max(left + 1, width.value - right),
    top,
    bottom: props.height - bottom,
    innerWidth: Math.max(1, width.value - left - right),
    innerHeight: Math.max(1, props.height - top - bottom)
  }
})

const visible = computed(() => props.series.filter((s) => !hidden.value.includes(s.key)))

const values = computed(() =>
  visible.value.map((s) => props.points.map((p) => Number(p[s.key]) || 0))
)

// 纵轴上限取整到 1/2/5 的整数倍，刻度数字才好读。
function niceCeil(value) {
  if (value <= 5) return 5
  const exponent = Math.pow(10, Math.floor(Math.log10(value)))
  const base = value / exponent
  const step = base <= 1 ? 1 : base <= 2 ? 2 : base <= 5 ? 5 : 10
  return step * exponent
}

const max = computed(() => niceCeil(Math.max(1, ...values.value.flat())))

function xAt(index) {
  if (count.value <= 1) return (plot.value.left + plot.value.right) / 2
  return plot.value.left + (index / (count.value - 1)) * plot.value.innerWidth
}

function yAt(value) {
  return plot.value.bottom - (value / max.value) * plot.value.innerHeight
}

function pathOf(list) {
  if (list.length < 2) return ''
  return list
    .map((v, i) => `${i === 0 ? 'M' : 'L'}${xAt(i).toFixed(1)},${yAt(v).toFixed(1)}`)
    .join(' ')
}

const lines = computed(() =>
  visible.value.map((s, i) => ({
    ...s,
    d: pathOf(values.value[i]),
    peak: Math.max(0, ...(values.value[i] || []))
  }))
)

const yTicks = computed(() =>
  [0, 0.5, 1].map((ratio) => ({
    value: Math.round(max.value * ratio),
    y: yAt(max.value * ratio)
  }))
)

// 横轴刻度：按宽度取 3 到 5 个，时刻用后端给的 minute，不在前端重新格式化。
const xTicks = computed(() => {
  const total = count.value
  if (!total) return []
  const wanted = width.value < 560 ? 3 : 5
  const stride = Math.max(1, Math.ceil((total - 1) / wanted))
  const ticks = []
  for (let i = total - 1; i >= 0; i -= stride) {
    ticks.unshift(i)
  }
  return ticks.map((index, order) => {
    let anchor = 'middle'
    if (index === 0) anchor = 'start'
    if (index === total - 1) anchor = 'end'
    return {
      key: `${index}-${order}`,
      x: xAt(index),
      text: props.points[index]?.minute || '',
      anchor
    }
  })
})

// 悬停：按 x 坐标找最近的点，不做跟随鼠标的自由浮动，窄屏上不会乱跳。
const hoverIndex = ref(-1)

const hover = computed(() => {
  const index = hoverIndex.value
  if (index < 0 || index >= count.value) return null
  const point = props.points[index] || {}
  const dots = visible.value.map(() => ({ x: xAt(index) }))
  return {
    index,
    x: xAt(index),
    point,
    dots
  }
})

const tooltipLeft = computed(() => {
  if (!hover.value) return 0
  const boxWidth = 176
  return Math.min(Math.max(hover.value.x + 12, 4), Math.max(4, width.value - boxWidth - 4))
})

// 提示行：先画出来的序列，再补只出现在提示里的字段。
const tooltipRows = computed(() => {
  if (!hover.value) return []
  const point = hover.value.point
  const rows = visible.value.map((s) => ({
    key: 's-' + s.key,
    label: s.label,
    value: (Number(point[s.key]) || 0) + (s.unit || '')
  }))
  for (const item of props.extra) {
    rows.push({
      key: 'e-' + item.key,
      label: item.label,
      value: (Number(point[item.key]) || 0) + (item.unit || '')
    })
  }
  return rows
})

function onMove(event) {
  if (!count.value) return
  const svg = event.currentTarget.ownerSVGElement || event.currentTarget
  const rect = svg.getBoundingClientRect()
  const px = event.clientX - rect.left
  const ratio = (px - plot.value.left) / plot.value.innerWidth
  const index = Math.round(ratio * (count.value - 1))
  hoverIndex.value = Math.min(count.value - 1, Math.max(0, index))
}

function clearHover() {
  hoverIndex.value = -1
}

function toggle(key) {
  const index = hidden.value.indexOf(key)
  if (index >= 0) {
    hidden.value.splice(index, 1)
    return
  }
  if (hidden.value.length >= props.series.length - 1) return
  hidden.value.push(key)
}

const empty = computed(() =>
  props.points.every((point) => props.series.every((s) => !Number(point[s.key])))
)
</script>

<template>
  <div ref="container" class="chart">
    <svg :width="width" :height="height" class="plot">
      <!-- 网格与纵轴刻度 -->
      <g>
        <template v-for="tick in yTicks" :key="'y' + tick.value">
          <line class="grid" :x1="plot.left" :x2="plot.right" :y1="tick.y" :y2="tick.y" />
          <text class="axis" :x="plot.left - 6" :y="tick.y + 3" text-anchor="end">{{ tick.value }}</text>
        </template>
      </g>

      <!-- 横轴刻度 -->
      <g>
        <text
          v-for="tick in xTicks"
          :key="tick.key"
          class="axis"
          :x="tick.x"
          :y="height - 6"
          :text-anchor="tick.anchor"
        >{{ tick.text }}</text>
      </g>

      <!-- 折线 -->
      <path
        v-for="line in lines"
        :key="line.key"
        :d="line.d"
        :stroke="line.color"
        fill="none"
        stroke-width="2"
        stroke-linejoin="round"
        stroke-linecap="round"
      />

      <!-- 悬停竖线与数据点 -->
      <g v-if="hover">
        <line class="guide" :x1="hover.x" :x2="hover.x" :y1="plot.top" :y2="plot.bottom" />
        <circle
          v-for="(dot, i) in hover.dots"
          :key="'dot' + i"
          :cx="dot.x"
          :cy="yAt(values[i][hover.index] || 0)"
          r="3.5"
          :fill="visible[i].color"
          class="dot"
        />
      </g>

      <!-- 命中区域铺满整块画布，鼠标在任意高度都能取到点 -->
      <rect
        class="hit"
        :x="plot.left"
        :y="plot.top"
        :width="Math.max(1, plot.innerWidth)"
        :height="Math.max(1, plot.innerHeight)"
        @mousemove="onMove"
        @mouseleave="clearHover"
      />
    </svg>

    <div v-if="hover" class="tip" :style="{ left: tooltipLeft + 'px' }">
      <div class="tip-at">{{ hover.point.at || hover.point.minute }}</div>
      <div v-for="row in tooltipRows" :key="row.key" class="tip-row">
        <span>{{ row.label }}</span><b>{{ row.value }}</b>
      </div>
    </div>

    <div v-if="empty" class="empty muted">{{ emptyText }}</div>

    <div class="legend">
      <span
        v-for="item in series"
        :key="item.key"
        class="legend-item"
        :class="{ off: hidden.includes(item.key) }"
        @click="toggle(item.key)"
      >
        <i :style="{ background: item.color }" />{{ item.label }}
        <em v-if="!hidden.includes(item.key)">峰值 {{ lines.find((l) => l.key === item.key)?.peak ?? 0 }}</em>
      </span>
      <span class="muted">悬停查看明细</span>
    </div>
  </div>
</template>

<style scoped>
.chart {
  position: relative;
  width: 100%;
  background: var(--el-bg-color);
  border: 1px solid var(--el-border-color-light);
  border-radius: 8px;
  padding: 8px;
  box-sizing: border-box;
}
.plot { display: block; max-width: 100%; }
.grid { stroke: var(--el-border-color-lighter); stroke-width: 1; }
.guide { stroke: var(--el-text-color-placeholder); stroke-width: 1; stroke-dasharray: 3 3; }
.axis { fill: var(--el-text-color-secondary); font-size: 11px; }
.dot { stroke: var(--el-bg-color); stroke-width: 1.5; }
.hit { fill: transparent; }
.empty {
  position: absolute;
  inset: 0;
  display: flex;
  align-items: center;
  justify-content: center;
  pointer-events: none;
}
.tip {
  position: absolute;
  top: 8px;
  width: 176px;
  padding: 6px 8px;
  background: var(--el-bg-color-overlay);
  border: 1px solid var(--el-border-color-light);
  border-radius: 6px;
  box-shadow: 0 2px 12px rgba(0, 0, 0, .12);
  font-size: 12px;
  pointer-events: none;
}
.tip-at { color: var(--el-text-color-regular); margin-bottom: 4px; }
.tip-row { display: flex; justify-content: space-between; color: var(--el-text-color-secondary); line-height: 1.6; }
.tip-row b { color: var(--el-text-color-primary); font-weight: 500; }
.legend {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 14px;
  font-size: 12px;
  color: var(--el-text-color-regular);
  padding: 4px 6px 0;
}
.legend-item { display: inline-flex; align-items: center; cursor: pointer; user-select: none; }
.legend-item.off { opacity: .45; }
.legend-item em { font-style: normal; color: var(--el-text-color-secondary); margin-left: 5px; }
.legend i {
  display: inline-block;
  width: 10px;
  height: 3px;
  border-radius: 2px;
  margin-right: 5px;
}
</style>
