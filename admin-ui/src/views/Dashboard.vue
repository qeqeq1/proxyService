<script setup>
import { computed, ref } from 'vue'
import { api } from '../api'
import { usePolling } from '../usePolling'
import LineChart from '../components/LineChart.vue'

const status = ref({})
const metrics = ref({})
const system = ref({})
const nodes = ref([])
const range = ref('1h')
const error = ref('')

const sessions = computed(() => status.value.sessions ?? 0)
const maxSessions = computed(() => status.value.maxSessions ?? 0)
const store = computed(() => status.value.store || {})
const total = computed(() => metrics.value.totalRequests ?? 0)
const errors = computed(() => metrics.value.totalErrors ?? 0)
const errorRate = computed(() => (total.value > 0 ? (errors.value * 100) / total.value : 0))
const p95 = computed(() => metrics.value.latency?.p95 ?? 0)
const events = computed(() => metrics.value.events || [])
const series = computed(() => metrics.value.series || [])
const targets = computed(() => metrics.value.targets || [])
const outcomes = computed(() => Object.entries(metrics.value.outcomes || {}).sort((a, b) => b[1] - a[1]))
const limiter = computed(() => status.value.limiter || {})
const latency = computed(() => metrics.value.latency || {})
const onlineNodes = computed(() => nodes.value.filter((n) => n.online).length)
const tunnelNodes = computed(() => nodes.value.filter((n) => n.online && n.tunnel).length)
const flagged = computed(() => metrics.value.flagged ?? 0)
const suspected = computed(() => !!metrics.value.suspected)
const cpu = computed(() => system.value.supported ? system.value.cpu : null)
const memPct = computed(() => {
  if (!system.value.supported || !system.value.memTotal) return null
  return (system.value.memUsed * 100) / system.value.memTotal
})
const rx = computed(() => system.value.rxKBs ?? 0)
const storeError = computed(() => store.value.lastErr || '')
const storeSize = computed(() => {
  const bytes = store.value.fileBytes || 0
  if (bytes <= 0) return ''
  return bytes > 1024 * 1024 ? (bytes / 1024 / 1024).toFixed(1) + ' MB' : Math.round(bytes / 1024) + ' KB'
})
const lastSave = computed(() => {
  const raw = store.value.lastSaveAt
  if (!raw) return '—'
  const at = new Date(raw)
  if (Number.isNaN(at.getTime())) return '—'
  return at.toLocaleTimeString('zh-CN', { hour12: false })
})
const tx = computed(() => system.value.txKBs ?? 0)
const freezeRecent = computed(() => status.value.freezeRecent ?? 0)

async function load() {
  try {
    const [s, m, sys, n] = await Promise.all([api.status(), api.metrics(range.value), api.system(), api.nodes()])
    status.value = s
    metrics.value = m
    system.value = sys || {}
    nodes.value = n.nodes || []
    error.value = ''
  } catch (e) {
    error.value = e.message
  }
}

usePolling(load, 5000)

function outcomeLabel(value) {
  const labels = {
    ok: '正常',
    upstream_4xx: '上游 4xx',
    upstream_5xx: '上游 5xx',
    upstream_blocked: '上游拦截',
    upstream_timeout: '上游超时',
    session_required: '需重登',
    rate_limited: '限流',
    invalid_request: '请求无效',
    upstream_error: '代理错误'
  }
  return labels[value] || value
}
</script>

<template>
  <div class="page">
    <el-alert
      v-if="freezeRecent > 0"
      type="error"
      show-icon
      :closable="false"
      class="mb"
      :title="`最近一小时命中冻结页 ${freezeRecent} 次，最后一次 ${status.freezeLast || ''}，出口 ${status.freezeLastNode || '本机'}`"
    />
    <el-alert v-if="error" type="warning" show-icon :closable="false" class="mb" :title="error" />
    <el-alert v-if="storeError" type="error" show-icon :closable="false" class="mb"
              :title="'凭据库写入失败：' + storeError" />

    <div class="card-grid">
      <div class="stat">
        <div class="stat-label">活动会话</div>
        <div class="stat-value">{{ sessions }} <span class="muted">/ {{ maxSessions }}</span></div>
      </div>
      <div class="stat">
        <div class="stat-label">凭据库条目</div>
        <div class="stat-value">{{ store.entries ?? 0 }} <span class="muted">/ {{ store.maxEntries ?? '-' }}</span></div>
      </div>
      <div class="stat">
        <div class="stat-label">即将过期</div>
        <div class="stat-value" :class="{ warn: (store.expiringSoon || 0) > 0 }">{{ store.expiringSoon ?? 0 }}</div>
      </div>
      <div class="stat">
        <div class="stat-label">请求总数</div>
        <div class="stat-value">{{ total }}</div>
      </div>
      <div class="stat">
        <div class="stat-label">错误率</div>
        <div class="stat-value" :class="{ warn: errorRate >= 20 }">{{ errorRate.toFixed(1) }}%</div>
      </div>
      <div class="stat">
        <div class="stat-label">p95 耗时</div>
        <div class="stat-value">{{ p95 }} ms</div>
      </div>
      <div class="stat">
        <div class="stat-label">凭据存储</div>
        <div class="stat-value" style="font-size: 16px">{{ store.encrypted ? 'AES-GCM' : '明文' }}</div>
      </div>
      <div class="stat">
        <div class="stat-label">运行时长</div>
        <div class="stat-value" style="font-size: 16px">{{ status.uptime || '-' }}</div>
      </div>
    </div>

    <div class="card-grid mt">
      <div class="stat">
        <div class="stat-label">在线节点</div>
        <div class="stat-value">{{ onlineNodes }} <span class="muted">/ {{ nodes.length }}</span></div>
      </div>
      <div class="stat">
        <div class="stat-label">隧道正常</div>
        <div class="stat-value" :class="{ warn: tunnelNodes < onlineNodes }">{{ tunnelNodes }}</div>
      </div>
      <div class="stat">
        <div class="stat-label">在途请求</div>
        <div class="stat-value">{{ limiter.inFlight ?? 0 }} <span class="muted">/ {{ limiter.maxInFlight ?? '-' }}</span></div>
      </div>
      <div class="stat">
        <div class="stat-label">被限流拒绝</div>
        <div class="stat-value" :class="{ warn: (limiter.rejected || 0) > 0 }">{{ limiter.rejected ?? 0 }}</div>
      </div>
      <div class="stat">
        <div class="stat-label">p50 延迟</div>
        <div class="stat-value">{{ latency.p50 ?? 0 }} ms</div>
      </div>
      <div class="stat">
        <div class="stat-label">最大延迟</div>
        <div class="stat-value">{{ latency.max ?? 0 }} ms</div>
      </div>
      <div class="stat">
        <div class="stat-label">需重登</div>
        <div class="stat-value" :class="{ warn: flagged > 0 }">{{ flagged }}</div>
      </div>
      <div class="stat">
        <div class="stat-label">会话状态</div>
        <div class="stat-value" style="font-size: 16px" :class="{ warn: suspected }">{{ suspected ? '多次需重登' : '正常' }}</div>
      </div>
      <div class="stat">
        <div class="stat-label">CPU</div>
        <div class="stat-value" :class="{ warn: cpu >= 80 }">{{ cpu == null ? '不支持' : cpu.toFixed(0) + '%' }}</div>
      </div>
      <div class="stat">
        <div class="stat-label">内存</div>
        <div class="stat-value" :class="{ warn: memPct >= 85 }">{{ memPct == null ? '不支持' : memPct.toFixed(0) + '%' }}</div>
      </div>
      <div class="stat">
        <div class="stat-label">入站 / 出站</div>
        <div class="stat-value" style="font-size: 16px">{{ rx.toFixed(0) }} / {{ tx.toFixed(0) }} KB/s</div>
      </div>
      <div class="stat">
        <div class="stat-label">凭据库写入</div>
        <div class="stat-value" style="font-size: 16px">{{ lastSave }}</div>
        <div class="muted" v-if="storeSize">{{ storeSize }}</div>
      </div>
    </div>

    <el-card shadow="never" class="mt">
      <template #header>
        <div class="toolbar" style="margin: 0">
          <span>请求趋势</span>
          <span style="flex: 1" />
          <el-radio-group v-model="range" size="small" @change="load">
            <el-radio-button value="1h">1 小时</el-radio-button>
            <el-radio-button value="6h">6 小时</el-radio-button>
            <el-radio-button value="24h">24 小时</el-radio-button>
          </el-radio-group>
        </div>
      </template>
      <LineChart :points="series" :height="160" />
    </el-card>

    <el-row :gutter="12" class="mt">
      <el-col :md="14" :xs="24">
        <el-card shadow="never">
          <template #header>上游目标</template>
          <el-table :data="targets" size="small" empty-text="还没有数据">
            <el-table-column prop="host" label="目标" min-width="180" show-overflow-tooltip />
            <el-table-column prop="requests" label="请求" width="90" />
            <el-table-column prop="errors" label="异常" width="90" />
            <el-table-column label="需重登" width="90">
              <template #default="{ row }">{{ row.flagged || 0 }}</template>
            </el-table-column>
            <el-table-column label="最后状态" width="100">
              <template #default="{ row }">{{ row.lastStatus || '—' }}</template>
            </el-table-column>
          </el-table>
        </el-card>
      </el-col>
      <el-col :md="10" :xs="24">
        <el-card shadow="never">
          <template #header>异常分类</template>
          <el-table :data="outcomes" size="small" empty-text="还没有数据">
            <el-table-column label="类型" min-width="140">
              <template #default="{ row }">{{ outcomeLabel(row[0]) }}</template>
            </el-table-column>
            <el-table-column label="次数" width="100">
              <template #default="{ row }">{{ row[1] }}</template>
            </el-table-column>
          </el-table>
        </el-card>
      </el-col>
    </el-row>

    <el-card shadow="never" class="mt">
      <template #header>
        <div class="toolbar" style="margin: 0">
          <span>最近异常</span>
        </div>
      </template>
      <el-table :data="events.slice(0, 50)" size="small" empty-text="最近没有异常">
        <el-table-column prop="at" label="时间" width="90" />
        <el-table-column prop="account" label="学号" width="130">
          <template #default="{ row }">{{ row.account || '—' }}</template>
        </el-table-column>
        <el-table-column prop="host" label="目标" min-width="170" show-overflow-tooltip />
        <el-table-column prop="path" label="路径" min-width="200" show-overflow-tooltip>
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
        <el-table-column label="类型" width="110">
          <template #default="{ row }">{{ outcomeLabel(row.outcome) }}</template>
        </el-table-column>
        <el-table-column label="详情" min-width="200" show-overflow-tooltip>
          <template #default="{ row }"><span class="mono muted">{{ row.error || '—' }}</span></template>
        </el-table-column>
      </el-table>
    </el-card>
  </div>
</template>

<style scoped>
.mb { margin-bottom: 12px; }
.mt { margin-top: 16px; }
</style>
