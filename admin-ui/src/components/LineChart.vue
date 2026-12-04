<script setup>
import { computed } from 'vue'

const props = defineProps({
  points: { type: Array, default: () => [] },
  height: { type: Number, default: 140 }
})

// 两个序列共用纵轴：请求量与异常数差一个量级，用同一刻度会压平异常线。
const series = computed(() => [
  { key: 'requests', color: '#409eff', values: props.points.map((p) => p.requests || 0) },
  { key: 'errors', color: '#f56c6c', values: props.points.map((p) => p.errors || 0) }
])

const max = computed(() => Math.max(1, ...series.value.flatMap((s) => s.values)))

const width = 1000
const pad = 8

function path(values) {
  if (values.length < 2) return ''
  const step = (width - pad * 2) / (values.length - 1)
  return values
    .map((v, i) => {
      const x = pad + step * i
      const y = props.height - pad - (v / max.value) * (props.height - pad * 2)
      return `${i === 0 ? 'M' : 'L'}${x.toFixed(1)},${y.toFixed(1)}`
    })
    .join(' ')
}

const empty = computed(() => props.points.every((p) => !p.requests && !p.errors))
</script>

<template>
  <div class="chart" :style="{ height: height + 'px' }">
    <svg :viewBox="`0 0 ${width} ${height}`" preserveAspectRatio="none">
      <line v-for="i in 4" :key="i" :x1="pad" :x2="width - pad"
            :y1="(height / 4) * i" :y2="(height / 4) * i" stroke="#ebeef5" stroke-width="1" />
      <path v-for="s in series" :key="s.key" :d="path(s.values)" fill="none"
            :stroke="s.color" stroke-width="2" vector-effect="non-scaling-stroke" />
    </svg>
    <div v-if="empty" class="empty muted">这段时间没有请求</div>
    <div class="legend">
      <span><i style="background: #409eff" />请求</span>
      <span><i style="background: #f56c6c" />异常</span>
      <span class="muted">峰值 {{ max }}</span>
    </div>
  </div>
</template>

<style scoped>
.chart { position: relative; background: #fff; border: 1px solid #e4e7ed; border-radius: 8px; padding: 8px; }
svg { width: 100%; height: calc(100% - 22px); display: block; }
.empty { position: absolute; inset: 0; display: flex; align-items: center; justify-content: center; }
.legend { display: flex; gap: 14px; font-size: 12px; color: #606266; padding: 4px 6px 0; }
.legend i { display: inline-block; width: 10px; height: 3px; border-radius: 2px; margin-right: 5px; vertical-align: middle; }
</style>
