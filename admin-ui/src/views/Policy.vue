<script setup>
import { ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { api } from '../api'
import { usePolling } from '../usePolling'

const base = ref([])
const extra = ref([])
const value = ref('')
const error = ref('')

async function load() {
  try {
    const data = await api.allowlist()
    base.value = data.base || []
    extra.value = data.extra || []
    error.value = ''
  } catch (e) {
    error.value = e.message
  }
}

usePolling(load, 10000)

async function add() {
  const target = value.value.trim()
  if (!target) return
  try {
    await api.allowlistAction('add', target)
    value.value = ''
    ElMessage.success('已添加')
    load()
  } catch (e) {
    ElMessage.error(e.message)
  }
}

async function remove(item) {
  try {
    await ElMessageBox.confirm(`移除 ${item.value}？`, '移除白名单', { type: 'warning' })
  } catch {
    return
  }
  try {
    await api.allowlistAction('remove', item.value)
    ElMessage.success('已移除')
    load()
  } catch (e) {
    ElMessage.error(e.message)
  }
}
</script>

<template>
  <div class="page">
    <el-alert v-if="error" type="warning" show-icon :closable="false" class="mb" :title="error" />

    <el-card shadow="never" class="mb">
      <template #header>新增目标</template>
      <div class="toolbar" style="margin: 0">
        <el-input v-model="value" placeholder="域名、后缀或 CIDR，例如 bkjw.njust.edu.cn" style="width: 360px" @keyup.enter="add" />
        <el-button type="primary" @click="add">添加</el-button>
        <span class="muted">启动参数里的条目是基线，不能在这里删除</span>
      </div>
    </el-card>

    <el-card shadow="never" class="mb">
      <template #header>启动参数基线 {{ base.length }}</template>
      <el-tag v-for="item in base" :key="item" class="tag" type="info" effect="plain">{{ item }}</el-tag>
      <span v-if="!base.length" class="muted">没有基线条目</span>
    </el-card>

    <el-card shadow="never">
      <template #header>后台添加 {{ extra.length }}</template>
      <el-table :data="extra" size="small" empty-text="还没有后台添加的条目">
        <el-table-column prop="value" label="条目" min-width="240">
          <template #default="{ row }"><span class="mono">{{ row.value }}</span></template>
        </el-table-column>
        <el-table-column prop="addedAt" label="添加时间" width="170" />
        <el-table-column prop="addedBy" label="操作人" width="120" />
        <el-table-column label="操作" width="90">
          <template #default="{ row }">
            <el-button size="small" link type="danger" @click="remove(row)">移除</el-button>
          </template>
        </el-table-column>
      </el-table>
    </el-card>
  </div>
</template>

<style scoped>
.mb { margin-bottom: 12px; }
.tag { margin: 0 6px 6px 0; }
</style>
