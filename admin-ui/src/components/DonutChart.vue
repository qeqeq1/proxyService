<script setup>
import { computed } from 'vue'

const props = defineProps({
  // slices: { label, value, color }
  slices: { type: Array, default: () => [] },
  size: { type: Number, default: 168 },
  unit: { type: String, default: '' },
  centerLabel: { type: String, default: '合计' },
  emptyText: { type: String, default: '还没有数据' },
  colors: {
    type: Array,
    default: () => ['#409eff', '#67c23a', '#e6a23c', '#f56c6c', '#909399', '#9a8ae6', '#36cfc9']
  }
})

const total = computed(() => props.slices.reduce((sum, item) => sum + (Number(item.value) || 0), 0))

const stroke = computed(() => Math.round(props.size * 0.16))
const radius = computed(() => (props.size - stroke.value) / 2)
const circumference = computed(() => 2 * Math.PI * radius.value)

// 环形用 stroke-dasharray 画：每段自己算长度与累积偏移，不需要算弧线路径。
const arcs = computed(() => {
  let offset = 0
  return props.slices.map((item, index) => {
    const value = Number(item.value) || 0
    const length = total.value > 0 ? (value / total.value) * circumference.value : 0
    const arc = {
      key: item.label + index,
      color: item.color || props.colors[index % props.colors.length],
      length,
      offset
    }
    offset += length
    return arc
  })
})

const legend = computed(() =>
  props.slices.map((item, index) => ({
    key: item.label + index,
    label: item.label,
    value: item.value,
    color: item.color || props.colors[index % props.colors.length],
    percent: total.value > 0 ? ((Number(item.value) || 0) * 100 / total.value).toFixed(1) + '%' : '0%'
  }))
)
</script>

<template>
  <div class="donut">
    <div v-if="!total" class="empty muted">{{ emptyText }}</div>
    <template v-else>
      <svg :width="size" :height="size" :viewBox="`0 0 ${size} ${size}`" class="ring">
        <g :transform="`rotate(-90 ${size / 2} ${size / 2})`">
          <circle
            v-for="arc in arcs"
            :key="arc.key"
            :cx="size / 2"
            :cy="size / 2"
            :r="radius"
            fill="none"
            :stroke="arc.color"
            :stroke-width="stroke"
            :stroke-dasharray="`${arc.length} ${Math.max(0, circumference - arc.length)}`"
            :stroke-dashoffset="-arc.offset"
          />
        </g>
        <text class="center-value" :x="size / 2" :y="size / 2 - 2" text-anchor="middle">{{ total }}{{ unit }}</text>
        <text class="center-label" :x="size / 2" :y="size / 2 + 16" text-anchor="middle">{{ centerLabel }}</text>
      </svg>
      <div class="legend">
        <div v-for="item in legend" :key="item.key" class="legend-row">
          <i :style="{ background: item.color }" />
          <span class="legend-label" :title="item.label">{{ item.label }}</span>
          <span class="legend-value">{{ item.value }}{{ unit }}</span>
          <span class="legend-percent muted">{{ item.percent }}</span>
        </div>
      </div>
    </template>
  </div>
</template>

<style scoped>
.donut { display: flex; align-items: center; gap: 16px; flex-wrap: wrap; }
.ring { flex: 0 0 auto; }
.center-value { fill: var(--el-text-color-primary); font-size: 20px; font-weight: 600; }
.center-label { fill: var(--el-text-color-secondary); font-size: 11px; }
.legend { flex: 1 1 160px; min-width: 0; display: flex; flex-direction: column; gap: 6px; font-size: 12px; }
.legend-row { display: flex; align-items: center; gap: 6px; }
.legend-row i { width: 8px; height: 8px; border-radius: 2px; flex: 0 0 auto; }
.legend-label { color: var(--el-text-color-regular); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.legend-value { margin-left: auto; color: var(--el-text-color-primary); }
.legend-percent { width: 48px; text-align: right; }
.empty { padding: 24px 0; text-align: center; width: 100%; }
</style>
