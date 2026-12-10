<script setup>
import { computed } from 'vue'

const props = defineProps({
  // rows: { label, value, secondary, note }
  rows: { type: Array, default: () => [] },
  unit: { type: String, default: '' },
  emptyText: { type: String, default: '还没有数据' },
  color: { type: String, default: '#409eff' },
  secondaryColor: { type: String, default: '#f56c6c' },
  maxItems: { type: Number, default: 0 }
})

const view = computed(() => (props.maxItems > 0 ? props.rows.slice(0, props.maxItems) : props.rows))

// 条形长度按最大值归一，不按总量：占比很小的长尾也能看出相对大小。
const peak = computed(() => Math.max(1, ...view.value.map((row) => Number(row.value) || 0)))
const total = computed(() => view.value.reduce((sum, row) => sum + (Number(row.value) || 0), 0))

function widthOf(value) {
  return Math.max(0, Math.min(100, ((Number(value) || 0) / peak.value) * 100))
}

function shareOf(value) {
  if (!total.value) return ''
  return ((Number(value) || 0) * 100 / total.value).toFixed(1) + '%'
}

// 异常段贴在正常段的右端：secondary 是 value 的子集，不能从 0 开始画。
function errorLeft(row) {
  return widthOf(Math.max(0, (Number(row.value) || 0) - (Number(row.secondary) || 0)))
}
</script>

<template>
  <div class="barlist">
    <div v-if="!view.length" class="empty muted">{{ emptyText }}</div>
    <div v-for="(row, index) in view" :key="row.label + index" class="row">
      <div class="head">
        <span class="label" :title="row.label">{{ row.label }}</span>
        <span class="value">
          {{ row.value }}{{ unit }}
          <em v-if="total">{{ shareOf(row.value) }}</em>
        </span>
      </div>
      <div class="track">
        <div class="fill" :style="{ width: widthOf(row.value) + '%', background: color }" />
        <div
          v-if="row.secondary"
          class="fill error"
          :style="{ left: errorLeft(row) + '%', width: widthOf(row.secondary) + '%', background: secondaryColor }"
        />
      </div>
      <div v-if="row.note" class="note muted">{{ row.note }}</div>
    </div>
  </div>
</template>

<style scoped>
.barlist { display: flex; flex-direction: column; gap: 10px; }
.row { min-width: 0; }
.head { display: flex; align-items: baseline; justify-content: space-between; gap: 8px; font-size: 12px; }
.label { color: var(--el-text-color-regular); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.value { color: var(--el-text-color-primary); white-space: nowrap; }
.value em { font-style: normal; color: var(--el-text-color-secondary); margin-left: 6px; }
.track {
  position: relative;
  height: 8px;
  margin-top: 4px;
  border-radius: 4px;
  background: var(--el-fill-color-light);
  overflow: hidden;
}
.fill { position: absolute; top: 0; left: 0; height: 100%; border-radius: 4px; }
.note { margin-top: 3px; }
.empty { padding: 24px 0; text-align: center; }
</style>
