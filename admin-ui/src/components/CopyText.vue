<script setup>
import { ElMessage } from 'element-plus'

const props = defineProps({
  text: { type: String, default: '' },
  label: { type: String, default: '' }
})

async function copy() {
  if (!props.text) return
  try {
    await navigator.clipboard.writeText(props.text)
    ElMessage.success('已复制')
  } catch {
    ElMessage.warning('复制失败，请手动选择')
  }
}
</script>

<template>
  <span class="copy mono" :title="'点击复制 ' + text" @click.stop="copy">
    <slot>{{ label || text }}</slot>
  </span>
</template>

<style scoped>
.copy { cursor: pointer; border-bottom: 1px dashed #c0c4cc; }
.copy:hover { color: #409eff; border-bottom-color: #409eff; }
</style>
