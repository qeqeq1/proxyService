<script setup>
import { computed, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import { api } from '../api'
import { usePolling } from '../usePolling'

const tab = ref('requests')
const requests = ref([])
const events = ref([])
const freezes = ref([])
const history = ref([])
const historyLoading = ref(false)
const error = ref('')
const route = useRoute()
const drawer = ref({ visible: false, row: null, kind: 'requests' })
const freezeFrame = ref({ visible: false, id: '', at: '' })

// 筛选：出口、状态段、关键词（目标、路径、学号、错误文本）。
const nodeFilter = ref('')
const statusFilter = ref('')
const keyword = ref('')

const nodeOptions = computed(() => {
  const set = new Set()
  for (const row of [...requests.value, ...events.value]) {
    set.add(row.node || '本机')
  }
  return [...set].sort()
})

function statusBucket(status) {
  if (!status) return 'none'
  if (status < 300) return '2xx'
  if (status < 400) return '3xx'
  if (status < 500) return '4xx'
  return '5xx'
}

function match(row) {
  if (nodeFilter.value && (row.node || '本机') !== nodeFilter.value) return false
  if (statusFilter.value && statusBucket(row.status) !== statusFilter.value) return false
  const key = keyword.value.trim().toLowerCase()
  if (!key) return true
  return [row.account, row.host, row.path, row.error].some((v) => (v || '').toLowerCase().includes(key))
}

const filteredRequests = computed(() => requests.value.filter(match))
const filteredEvents = computed(() => events.value.filter(match))

// 从仪表盘或会话页跳过来时带上查询参数：?tab=freezes&q=学号。
watch(
  () => route.query,
  (query) => {
    if (query.tab && ['requests', 'events', 'freezes'].includes(String(query.tab))) tab.value = String(query.tab)
    if (query.q !== undefined) keyword.value = String(query.q)
  },
  { immediate: true }
)

function openRow(row, kind) {
  drawer.value = { visible: true, row, kind }
}

function openFreezeBody(row) {
  freezeFrame.value = { visible: true, id: row.id, at: row.at || '' }
}

const freezeSrc = computed(() =>
  freezeFrame.value.id ? '/__admin__/api/freezes/body?id=' + encodeURIComponent(freezeFrame.value.id) : '')

function filterByAccount(account) {
  if (!account) return
  keyword.value = account
}

async function copyText(text) {
  try {
    await navigator.clipboard.writeText(text)
    ElMessage.success('已复制')
  } catch {
    ElMessage.warning('复制失败，请手动选择')
  }
}

const drawerRows = computed(() => {
  const row = drawer.value.row
  if (!row) return []
  const labels = {
    at: '时间', account: '学号', host: '目标', path: '路径', node: '出口', status: '状态',
    millis: '耗时(ms)', outcome: '类型', error: '错误', nodeId: '节点', remoteIp: '来源 IP',
    size: '大小(字节)', id: '编号'
  }
  return Object.entries(row)
    .filter(([key]) => labels[key])
    .map(([key, value]) => ({ label: labels[key], value: value === '' || value == null ? '—' : String(value) }))
})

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

// 历史日志：走落盘的请求表，覆盖最近 7 天。
async function loadHistory() {
  historyLoading.value = true
  try {
    const result = await api.searchRequests({
      q: keyword.value.trim(),
      node: nodeFilter.value,
      status: statusFilter.value,
      limit: 200
    })
    history.value = result.records || []
  } catch (e) {
    error.value = e.message
  } finally {
    historyLoading.value = false
  }
}

watch(tab, (value) => {
  if (value === 'history') loadHistory()
})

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
      <div class="toolbar">
        <el-select v-model="nodeFilter" placeholder="全部出口" clearable style="width: 160px">
          <el-option v-for="node in nodeOptions" :key="node" :label="node" :value="node" />
        </el-select>
        <el-select v-model="statusFilter" placeholder="全部状态" clearable style="width: 140px">
          <el-option label="2xx" value="2xx" />
          <el-option label="3xx" value="3xx" />
          <el-option label="4xx" value="4xx" />
          <el-option label="5xx" value="5xx" />
          <el-option label="无状态" value="none" />
        </el-select>
        <el-input v-model="keyword" placeholder="学号、目标、路径或错误文本" clearable style="width: 280px" />
        <span class="muted" v-if="tab !== 'freezes'">
          匹配 {{ tab === 'requests' ? filteredRequests.length : filteredEvents.length }} 条
        </span>
      </div>
      <el-tabs v-model="tab">
        <el-tab-pane :label="`最近请求 ${requests.length}`" name="requests">
          <el-table :data="filteredRequests" size="small" empty-text="没有匹配的请求" row-class-name="clickable-row"
                    @row-click="(row) => openRow(row, 'requests')">
            <el-table-column prop="at" label="时间" width="90" />
            <el-table-column label="学号" width="130">
              <template #default="{ row }">
                <span v-if="row.account" class="link" @click.stop="filterByAccount(row.account)">{{ row.account }}</span>
                <span v-else class="muted">—</span>
              </template>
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

        <el-tab-pane :label="`历史日志 ${history.length}`" name="history">
          <div class="toolbar">
            <span class="muted">按上方条件查询落盘记录，保留最近 7 天</span>
            <span style="flex: 1" />
            <el-button size="small" :loading="historyLoading" @click="loadHistory">查询</el-button>
          </div>
          <el-table v-loading="historyLoading" :data="history" size="small" empty-text="没有匹配的历史记录"
                    row-class-name="clickable-row" @row-click="(row) => openRow(row, 'requests')">
            <el-table-column prop="at" label="时间" width="90" />
            <el-table-column label="学号" width="130">
              <template #default="{ row }">
                <span v-if="row.account" class="link" @click.stop="filterByAccount(row.account)">{{ row.account }}</span>
                <span v-else class="muted">—</span>
              </template>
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
            <el-table-column label="详情" min-width="200" show-overflow-tooltip>
              <template #default="{ row }"><span class="mono muted">{{ row.error || '—' }}</span></template>
            </el-table-column>
          </el-table>
        </el-tab-pane>

        <el-tab-pane :label="`最近异常 ${events.length}`" name="events">
          <el-table :data="filteredEvents" size="small" empty-text="没有匹配的异常" row-class-name="clickable-row"
                    @row-click="(row) => openRow(row, 'events')">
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
          <el-table :data="freezes" size="small" empty-text="还没有冻结记录" row-class-name="clickable-row"
                    @row-click="openFreezeBody">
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
            <el-table-column label="操作" width="100">
              <template #default="{ row }">
                <a class="mono" :href="`/__admin__/api/freezes/body?id=${encodeURIComponent(row.id)}`" target="_blank" rel="noopener">查看原文</a>
              </template>
            </el-table-column>
          </el-table>
        </el-tab-pane>
      </el-tabs>
    </el-card>

    <el-drawer v-model="freezeFrame.visible" :title="'冻结原文 ' + freezeFrame.at" size="70%">
      <iframe v-if="freezeSrc" :src="freezeSrc" sandbox="" class="freeze-frame" />
    </el-drawer>

    <el-drawer v-model="drawer.visible" title="请求详情" size="420px">
      <el-descriptions :column="1" size="small" border>
        <el-descriptions-item v-for="item in drawerRows" :key="item.label" :label="item.label">
          <span class="mono" style="word-break: break-all">{{ item.value }}</span>
        </el-descriptions-item>
      </el-descriptions>
      <div style="margin-top: 12px" v-if="drawer.row && drawer.row.error">
        <el-button size="small" @click="copyText(drawer.row.error)">复制错误文本</el-button>
      </div>
    </el-drawer>
  </div>
</template>

<style scoped>
.mb { margin-bottom: 12px; }
.link { color: #409eff; cursor: pointer; }
.link:hover { text-decoration: underline; }
:deep(.clickable-row) { cursor: pointer; }
.freeze-frame { width: 100%; height: 100%; border: 0; background: #fff; }
</style>
