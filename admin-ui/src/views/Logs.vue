<script setup>
import { ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { api } from '../api'
import { usePolling } from '../usePolling'

const tab = ref('requests')
const requests = ref([])
const events = ref([])
const freezes = ref([])
const error = ref('')

async function load() {
  try {
    const [r, m, f] = await Promise.all([api.requests(50), api.metrics('1h'), api.freezes()])
    requests.value = r.requests || []
    events.value = m.events || []
    freezes.value = f.items || []
    error.value = ''
  } catch (e) {
    error.value = e.message
  }
}

usePolling(load, 5000)

async function clearFreezes() {
  try {
    await ElMessageBox.confirm('清空全部冻结记录？原文会一并删除，无法恢复。', '清空', { type: 'warning' })
  } catch {
    return
  }
  try {
    await api.clearFreezes()
    ElMessage.success('已清空')
    load()
  } catch (e) {
    ElMessage.error(e.message)
  }
}
</script>

<template>
  <div class="page">
    <el-alert v-if="error" type="warning" show-icon :closable="false" class="mb" :title="error" />
    <el-card shadow="never">
      <el-tabs v-model="tab">
        <el-tab-pane :label="`最近请求 ${requests.length}`" name="requests">
          <el-table :data="requests" size="small" empty-text="还没有请求">
            <el-table-column prop="at" label="时间" width="90" />
            <el-table-column label="学号" width="130">
              <template #default="{ row }">{{ row.account || '—' }}</template>
            </el-table-column>
            <el-table-column prop="host" label="目标" min-width="170" show-overflow-tooltip />
            <el-table-column prop="path" label="路径" min-width="220" show-overflow-tooltip>
              <template #default="{ row }"><span class="mono">{{ row.path || '/' }}</span></template>
            </el-table-column>
            <el-table-column label="出口" width="110">
              <template #default="{ row }">
                <span v-if="row.node">{{ row.node }}</span>
                <span v-else class="muted">本机</span>
              </template>
            </el-table-column>
            <el-table-column label="状态" width="70">
              <template #default="{ row }">{{ row.status || '—' }}</template>
            </el-table-column>
            <el-table-column label="耗时" width="90">
              <template #default="{ row }">{{ row.millis || 0 }} ms</template>
            </el-table-column>
            <el-table-column label="详情" min-width="200" show-overflow-tooltip>
              <template #default="{ row }"><span class="mono muted">{{ row.error || '—' }}</span></template>
            </el-table-column>
          </el-table>
        </el-tab-pane>

        <el-tab-pane :label="`最近异常 ${events.length}`" name="events">
          <el-table :data="events" size="small" empty-text="最近没有异常">
            <el-table-column prop="at" label="时间" width="90" />
            <el-table-column label="学号" width="130">
              <template #default="{ row }">{{ row.account || '—' }}</template>
            </el-table-column>
            <el-table-column prop="host" label="目标" min-width="170" show-overflow-tooltip />
            <el-table-column prop="path" label="路径" min-width="220" show-overflow-tooltip>
              <template #default="{ row }"><span class="mono">{{ row.path }}</span></template>
            </el-table-column>
            <el-table-column label="出口" width="110">
              <template #default="{ row }">
                <span v-if="row.node">{{ row.node }}</span>
                <span v-else class="muted">本机</span>
              </template>
            </el-table-column>
            <el-table-column label="状态" width="70">
              <template #default="{ row }">{{ row.status || '—' }}</template>
            </el-table-column>
            <el-table-column label="耗时" width="90">
              <template #default="{ row }">{{ row.millis || 0 }} ms</template>
            </el-table-column>
            <el-table-column prop="outcome" label="类型" width="120" />
            <el-table-column label="详情" min-width="200" show-overflow-tooltip>
              <template #default="{ row }"><span class="mono muted">{{ row.error || '—' }}</span></template>
            </el-table-column>
          </el-table>
        </el-tab-pane>

        <el-tab-pane :label="`冻结记录 ${freezes.length}`" name="freezes">
          <div class="toolbar">
            <span class="muted">命中冻结页时保存原文，保留最近 100 条或 30 天</span>
            <span style="flex: 1" />
            <el-button size="small" type="danger" plain @click="clearFreezes">清空</el-button>
          </div>
          <el-table :data="freezes" size="small" empty-text="还没有冻结记录">
            <el-table-column prop="at" label="时间" width="160" />
            <el-table-column label="学号" width="130">
              <template #default="{ row }">{{ row.account || '—' }}</template>
            </el-table-column>
            <el-table-column prop="host" label="目标" min-width="170" show-overflow-tooltip />
            <el-table-column prop="path" label="路径" min-width="200" show-overflow-tooltip>
              <template #default="{ row }"><span class="mono">{{ row.path }}</span></template>
            </el-table-column>
            <el-table-column label="节点" width="120">
              <template #default="{ row }">{{ row.nodeId || '本机' }}</template>
            </el-table-column>
            <el-table-column prop="status" label="状态" width="70" />
            <el-table-column label="大小" width="90">
              <template #default="{ row }">{{ Math.round((row.size || 0) / 1024) }} KB</template>
            </el-table-column>
          </el-table>
        </el-tab-pane>
      </el-tabs>
    </el-card>
  </div>
</template>

<style scoped>
.mb { margin-bottom: 12px; }
</style>
