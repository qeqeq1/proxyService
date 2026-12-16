<script setup>
import { computed, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { api } from '../api'
import CopyText from '../components/CopyText.vue'
import { usePolling } from '../usePolling'

const rows = ref([])
const error = ref('')
const creating = ref(false)
const createForm = ref({ id: '', name: '' })
const tokenDialog = ref({ visible: false, id: '', command: '' })

const version = ref('')
const stateFilter = ref('')
const keyword = ref('')

const filtered = computed(() => {
  const key = keyword.value.trim().toLowerCase()
  return rows.value.filter((row) => {
    if (stateFilter.value) {
      const tag = stateTag(row).label
      if (stateFilter.value === 'disabled' && !tag.includes('已禁用')) return false
      if (stateFilter.value === 'offline' && !tag.includes('未上线')) return false
      if (stateFilter.value === 'broken' && !tag.includes('隧道断开')) return false
      if (stateFilter.value === 'healthy' && tag !== '正常' && !tag.includes('降级')) return false
    }
    if (!key) return true
    return [row.id, row.name, row.publicIp, row.region, row.version, row.host?.hostname].some((v) => (v || '').toLowerCase().includes(key))
  })
})

async function load() {
  try {
    const [data, status] = await Promise.all([api.nodes(), api.status()])
    rows.value = data.nodes || []
    version.value = status.version || ''
    error.value = ''
  } catch (e) {
    error.value = e.message
  }
}

usePolling(load, 5000)

function stateTag(row) {
  if (!row.enabled) return { type: 'danger', label: '已禁用' }
  if (!row.online) return { type: 'warning', label: '未上线' }
  if (!row.tunnel) return { type: 'danger', label: '隧道断开' }
  if (row.state === 'draining') return { type: 'warning', label: '降级' }
  return { type: 'success', label: '正常' }
}

async function toggle(row) {
  const action = row.enabled ? 'disable' : 'enable'
  try {
    await api.nodeAction(action, row.id)
    ElMessage.success(action === 'disable' ? '已禁用' : '已启用')
    load()
  } catch (e) {
    ElMessage.error(e.message)
  }
}

async function saveLimits(row) {
  try {
    await api.nodeAction('update', row.id, { weight: row.weight, maxTasks: row.maxTasks })
    ElMessage.success('已保存')
  } catch (e) {
    ElMessage.error(e.message)
  }
}

async function rotate(row) {
  try {
    await ElMessageBox.confirm(`重置 ${row.id} 的令牌？旧令牌立即失效，agent 需要重新配置。`, '重置令牌', { type: 'warning' })
  } catch {
    return
  }
  try {
    const result = await api.nodeAction('rotate', row.id)
    tokenDialog.value = { visible: true, id: row.id, command: result.command || result.token }
  } catch (e) {
    ElMessage.error(e.message)
  }
}

async function remove(row) {
  try {
    await ElMessageBox.confirm(`删除节点 ${row.id}？在线 agent 会立即断开。`, '删除节点', { type: 'warning' })
  } catch {
    return
  }
  try {
    await api.nodeAction('delete', row.id)
    ElMessage.success('已删除')
    load()
  } catch (e) {
    ElMessage.error(e.message)
  }
}

async function create() {
  const id = createForm.value.id.trim()
  if (!id) return ElMessage.warning('节点 ID 不能为空')
  try {
    const result = await api.nodeAction('create', id, { name: createForm.value.name.trim() })
    creating.value = false
    createForm.value = { id: '', name: '' }
    tokenDialog.value = { visible: true, id, command: result.command || result.token }
    load()
  } catch (e) {
    ElMessage.error(e.message)
  }
}

async function copyCommand() {
  try {
    await navigator.clipboard.writeText(tokenDialog.value.command)
    ElMessage.success('已复制')
  } catch {
    ElMessage.warning('复制失败，请手动选择文本')
  }
}

function formatMB(mb) {
  if (mb == null) return '—'
  if (mb >= 1024) return `${(mb / 1024).toFixed(1)}G`
  return `${Math.round(mb)}M`
}

function formatRate(kbps) {
  if (kbps == null) return '—'
  if (kbps >= 1024) return `${(kbps / 1024).toFixed(1)} MB/s`
  return `${kbps < 10 ? kbps.toFixed(1) : Math.round(kbps)} KB/s`
}

function hostTitle(row) {
  return row.host?.hostname || ''
}

// 字段名与 Go 侧 hostInfo 的 json tag 一致（cpuPercent / memUsedMb / netRxKBps）。
function hostMetrics(row) {
  const host = row.host
  if (!host) return ''
  const parts = []
  if (typeof host.cpuPercent === 'number') parts.push(`CPU ${Math.round(host.cpuPercent)}%`)
  if (host.memTotalMb) parts.push(`内存 ${formatMB(host.memUsedMb || 0)}/${formatMB(host.memTotalMb)}`)
  if (host.diskTotalMb) parts.push(`磁盘 ${formatMB(host.diskUsedMb || 0)}/${formatMB(host.diskTotalMb)}`)
  if (typeof host.netRxKBps === 'number' || typeof host.netTxKBps === 'number') {
    parts.push(`↓${formatRate(host.netRxKBps || 0)} ↑${formatRate(host.netTxKBps || 0)}`)
  }
  return parts.join(' · ')
}
</script>

<template>
  <div class="page">
    <el-alert v-if="error" type="warning" show-icon :closable="false" class="mb" :title="error" />
    <div class="toolbar">
      <el-button type="primary" @click="creating = true">添加节点</el-button>
      <el-select v-model="stateFilter" placeholder="全部状态" clearable style="width: 140px">
        <el-option label="正常" value="healthy" />
        <el-option label="已禁用" value="disabled" />
        <el-option label="未上线" value="offline" />
        <el-option label="隧道断开" value="broken" />
      </el-select>
      <el-input v-model="keyword" placeholder="节点 ID、名称、出口 IP、属地或版本" clearable style="width: 280px" />
      <span class="muted">隧道断开表示心跳正常但数据面未建立，请求会退回 controller 直连</span>
    </div>

    <el-card shadow="never">
      <el-table :data="filtered" size="small" empty-text="没有匹配的节点">
        <el-table-column prop="id" label="节点" width="130" fixed>
          <template #default="{ row }"><CopyText :text="row.id" /></template>
        </el-table-column>
        <el-table-column prop="name" label="名称" width="130">
          <template #default="{ row }">{{ row.name || '—' }}</template>
        </el-table-column>
        <el-table-column label="状态" width="100">
          <template #default="{ row }">
            <el-tag :type="stateTag(row).type" size="small" effect="light">{{ stateTag(row).label }}</el-tag>
          </template>
        </el-table-column>
        <el-table-column label="主机" min-width="320">
          <template #default="{ row }">
            <div v-if="hostTitle(row)">{{ hostTitle(row) }}</div>
            <div v-if="hostMetrics(row)" class="muted metrics">{{ hostMetrics(row) }}</div>
            <div class="muted"><CopyText v-if="row.publicIp" :text="row.publicIp" /><span v-else>—</span></div>
            <div v-if="row.region" class="muted region">{{ row.region }}</div>
          </template>
        </el-table-column>
        <el-table-column label="版本" width="100">
          <template #default="{ row }">
            <el-tag v-if="row.version && row.version !== version" type="danger" size="small" effect="plain">{{ row.version }}</el-tag>
            <span v-else>{{ row.version || '—' }}</span>
          </template>
        </el-table-column>
        <el-table-column label="权重" width="100">
          <template #default="{ row }">
            <el-input-number v-model="row.weight" :min="1" :max="1000" size="small" controls-position="right" style="width: 84px" />
          </template>
        </el-table-column>
        <el-table-column label="上限" width="100">
          <template #default="{ row }">
            <el-input-number v-model="row.maxTasks" :min="0" :max="4096" size="small" controls-position="right" style="width: 84px" />
          </template>
        </el-table-column>
        <el-table-column prop="tasks" label="任务" width="70" />
        <el-table-column prop="errors" label="异常" width="70" />
        <el-table-column label="冻结" width="70">
          <template #default="{ row }">
            <el-tag v-if="row.freezes" type="danger" size="small">{{ row.freezes }}</el-tag>
            <span v-else>0</span>
          </template>
        </el-table-column>
        <el-table-column prop="inflight" label="在途" width="70" />
        <el-table-column label="最后心跳" width="110">
          <template #default="{ row }">{{ row.lastSeen || '—' }}</template>
        </el-table-column>
        <el-table-column label="操作" width="280" fixed="right">
          <template #default="{ row }">
            <el-button size="small" :type="row.enabled ? 'warning' : 'success'" link @click="toggle(row)">
              {{ row.enabled ? '禁用' : '启用' }}
            </el-button>
            <el-button size="small" link type="primary" @click="saveLimits(row)">保存</el-button>
            <el-button size="small" link @click="rotate(row)">重置令牌</el-button>
            <el-button size="small" link type="danger" @click="remove(row)">删除</el-button>
          </template>
        </el-table-column>
      </el-table>
    </el-card>

    <el-dialog v-model="creating" title="添加节点" width="420px">
      <el-form label-width="80px">
        <el-form-item label="节点 ID"><el-input v-model="createForm.id" placeholder="例如 tencent1" /></el-form-item>
        <el-form-item label="名称"><el-input v-model="createForm.name" placeholder="可选" /></el-form-item>
      </el-form>
      <template #footer>
        <el-button @click="creating = false">取消</el-button>
        <el-button type="primary" @click="create">创建</el-button>
      </template>
    </el-dialog>

    <el-dialog v-model="tokenDialog.visible" :title="`节点 ${tokenDialog.id} 的安装命令`" width="620px">
      <p class="muted">令牌只显示这一次，复制后妥善保存。</p>
      <pre class="mono command">{{ tokenDialog.command }}</pre>
      <template #footer>
        <el-button @click="tokenDialog.visible = false">关闭</el-button>
        <el-button type="primary" @click="copyCommand">复制</el-button>
      </template>
    </el-dialog>
  </div>
</template>

<style scoped>
.mb { margin-bottom: 12px; }
.command { white-space: pre-wrap; word-break: break-all; background: var(--el-fill-color-light); padding: 10px; border-radius: 6px; }
.metrics { margin-top: 2px; }
.region { margin-top: 2px; }
</style>
