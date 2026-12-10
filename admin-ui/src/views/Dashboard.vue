<script setup>
import { computed, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../api'
import { usePolling } from '../usePolling'
import BarList from '../components/BarList.vue'
import DonutChart from '../components/DonutChart.vue'
import LineChart from '../components/LineChart.vue'

const status = ref({})
const metrics = ref({})
const insights = ref({})
const system = ref({})
const nodes = ref([])
const range = ref('1h')
const router = useRouter()
const error = ref('')

const RANGE_SECONDS = {
  '30m': 1800,
  '1h': 3600,
  '6h': 21600,
  '12h': 43200,
  '24h': 86400,
  '3d': 259200,
  '7d': 604800
}
const RANGE_LABELS = {
  '30m': '近 30 分钟',
  '1h': '近 1 小时',
  '6h': '近 6 小时',
  '12h': '近 12 小时',
  '24h': '近 24 小时',
  '3d': '近 3 天',
  '7d': '近 7 天'
}
const RANGE_KEYS = Object.keys(RANGE_LABELS)
const STORAGE_KEY = 'admin.dashboard.cards'

const sessions = computed(() => status.value.sessions ?? 0)
const maxSessions = computed(() => status.value.maxSessions ?? 0)
const store = computed(() => status.value.store || {})
const limiter = computed(() => status.value.limiter || {})
const latency = computed(() => metrics.value.latency || {})
const total = computed(() => metrics.value.totalRequests ?? 0)
const errors = computed(() => metrics.value.totalErrors ?? 0)
const errorRate = computed(() => (total.value > 0 ? (errors.value * 100) / total.value : 0))
const events = computed(() => metrics.value.events || [])
const series = computed(() => metrics.value.series || [])
const freezeRecent = computed(() => status.value.freezeRecent ?? 0)
const storeError = computed(() => store.value.lastErr || '')

// —— 图表数据 ——
// 延时分位趋势与请求趋势共用同一份 seriesPoint，只是换几个字段画线。
const latencySeries = [
  { key: 'p50', label: 'p50', color: '#67c23a' },
  { key: 'p95', label: 'p95', color: '#e6a23c' },
  { key: 'maxMs', label: '最大', color: '#f56c6c' }
]
const latencyExtra = [{ key: 'requests', label: '请求' }]

// 状态码固定顺序与配色：红黄绿要和直觉一致，不能按数量排序。
const STATUS_ORDER = ['2xx', '3xx', '4xx', '5xx', 'none', 'other']
const STATUS_COLORS = {
  '2xx': '#67c23a',
  '3xx': '#909399',
  '4xx': '#e6a23c',
  '5xx': '#f56c6c',
  none: '#9a8ae6',
  other: '#cfd3dc'
}

const statusSlices = computed(() => {
  const rows = insights.value.statuses || []
  const sorted = [...rows].sort(
    (a, b) => STATUS_ORDER.indexOf(a.key) - STATUS_ORDER.indexOf(b.key)
  )
  return sorted.map((row) => ({
    label: row.label || row.key,
    value: row.count,
    color: STATUS_COLORS[row.key]
  }))
})

const nodeRows = computed(() =>
  (insights.value.nodes || []).map((row) => ({
    label: row.label || row.key,
    value: row.count,
    secondary: row.errors,
    note: `平均 ${row.avgMs} ms，最大 ${row.maxMs} ms`
  }))
)

const outcomeRows = computed(() =>
  (insights.value.outcomes || []).map((row) => ({
    label: outcomeLabel(row.key),
    value: row.count,
    note: `平均 ${row.avgMs} ms`
  }))
)

const accountRows = computed(() =>
  (insights.value.accounts || []).map((row) => ({
    label: row.key,
    value: row.count,
    secondary: row.errors
  }))
)

const hostRows = computed(() =>
  (insights.value.hosts || []).map((row) => ({
    label: row.key,
    value: row.count,
    secondary: row.errors,
    note: `平均 ${row.avgMs} ms`
  }))
)

// 平均 QPS：当前时间范围里的请求数除以秒数。
const qps = computed(() => {
  const seconds = RANGE_SECONDS[range.value] || 3600
  return total.value / seconds
})

const onlineNodes = computed(() => nodes.value.filter((n) => n.online).length)
const tunnelNodes = computed(() => nodes.value.filter((n) => n.online && n.tunnel).length)
const cpu = computed(() => (system.value.supported ? system.value.cpu : null))
const memPct = computed(() => {
  if (!system.value.supported || !system.value.memTotal) return null
  return (system.value.memUsed * 100) / system.value.memTotal
})

const lastSave = computed(() => {
  const raw = store.value.lastSaveAt
  if (!raw) return '—'
  const at = new Date(raw)
  return Number.isNaN(at.getTime()) ? '—' : at.toLocaleTimeString('zh-CN', { hour12: false })
})

const storeSize = computed(() => {
  const bytes = store.value.fileBytes || 0
  if (bytes <= 0) return ''
  return bytes > 1024 * 1024 ? (bytes / 1024 / 1024).toFixed(1) + ' MB' : Math.round(bytes / 1024) + ' KB'
})

const rangeLabel = computed(() => RANGE_LABELS[range.value] || '近 1 小时')

// 明细表用同一份 series，按时刻倒序，最新的在最上面。
const detailOpen = ref(false)
const seriesDesc = computed(() => [...series.value].reverse())

// 卡片目录。顺序即展示顺序，small 表示数值较长、用小字号。
const catalog = computed(() => [
  { key: 'sessions', label: '活动会话', value: `${sessions.value} / ${maxSessions.value}`, to: '/sessions' },
  { key: 'store', label: '凭据库条目', value: `${store.value.entries ?? 0} / ${store.value.maxEntries ?? '-'}` },
  { key: 'expiring', label: '即将过期', value: store.value.expiringSoon ?? 0, warn: (store.value.expiringSoon || 0) > 0 },
  { key: 'requests', label: `${rangeLabel.value}请求`, value: total.value, sub: `${errors.value} 个异常` },
  { key: 'qps', label: '平均 QPS', value: qps.value.toFixed(2) + ' /s', sub: `按${rangeLabel.value}折算` },
  { key: 'errorRate', label: '错误率', value: errorRate.value.toFixed(1) + '%', warn: errorRate.value >= 20 },
  { key: 'p95', label: 'p95 延迟', value: `${latency.value.p95 ?? 0} ms` },
  { key: 'p50', label: 'p50 延迟', value: `${latency.value.p50 ?? 0} ms` },
  { key: 'latencyMax', label: '最大延迟', value: `${latency.value.max ?? 0} ms` },
  { key: 'nodes', label: '在线节点', value: `${onlineNodes.value} / ${nodes.value.length}`, to: '/nodes' },
  { key: 'tunnel', label: '隧道正常', value: tunnelNodes.value, warn: tunnelNodes.value < onlineNodes.value, to: '/nodes' },
  { key: 'inflight', label: '在途请求', value: `${limiter.value.inFlight ?? 0} / ${limiter.value.maxInFlight ?? '-'}` },
  { key: 'rejected', label: '被限流拒绝', value: limiter.value.rejected ?? 0, warn: (limiter.value.rejected || 0) > 0 },
  { key: 'flagged', label: '需重登', value: metrics.value.flagged ?? 0, warn: (metrics.value.flagged || 0) > 0 },
  { key: 'suspected', label: '会话状态', value: metrics.value.suspected ? '多次需重登' : '正常', warn: !!metrics.value.suspected, small: true },
  {
    key: 'freeze',
    label: '最近一次被冻结',
    value: status.value.freezeLast ? status.value.freezeLast.slice(5) : '无记录',
    sub: freezeRecent.value > 0 ? `出口 ${status.value.freezeLastNode || '本机'}，近 1 小时 ${freezeRecent.value} 次` : '近 1 小时没有命中',
    warn: freezeRecent.value > 0,
    small: true,
    to: '/logs?tab=freezes'
  },
  { key: 'cpu', label: 'CPU', value: cpu.value == null ? '不支持' : cpu.value.toFixed(0) + '%', warn: cpu.value >= 80 },
  { key: 'mem', label: '内存', value: memPct.value == null ? '不支持' : memPct.value.toFixed(0) + '%', warn: memPct.value >= 85 },
  { key: 'net', label: '入站 / 出站', value: `${(system.value.rxKBs ?? 0).toFixed(0)} / ${(system.value.txKBs ?? 0).toFixed(0)} KB/s`, small: true },
  { key: 'storeWrite', label: '凭据库写入', value: lastSave.value, sub: storeSize.value, small: true },
  { key: 'encrypted', label: '凭据存储', value: store.value.encrypted ? 'AES-GCM' : '明文', warn: !store.value.encrypted, small: true },
  { key: 'uptime', label: '运行时长', value: status.value.uptime || '-', small: true }
])

const DEFAULT_CARDS = catalog.value.map((c) => c.key)

const visibleKeys = ref(DEFAULT_CARDS)
try {
  const saved = JSON.parse(localStorage.getItem(STORAGE_KEY) || 'null')
  if (Array.isArray(saved) && saved.length) visibleKeys.value = saved
} catch {
  /* 本地存储损坏就回默认 */
}

watch(visibleKeys, (value) => {
  localStorage.setItem(STORAGE_KEY, JSON.stringify(value))
}, { deep: true })

const visibleCards = computed(() => catalog.value.filter((c) => visibleKeys.value.includes(c.key)))

function resetCards() {
  visibleKeys.value = [...DEFAULT_CARDS]
}

async function load() {
  try {
    const [s, m, ins, sys, n] = await Promise.all([
      api.status(),
      api.metrics(range.value),
      api.insights(range.value),
      api.system(),
      api.nodes()
    ])
    status.value = s
    metrics.value = m
    insights.value = ins || {}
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
      :title="`最近一小时命中冻结页 ${freezeRecent} 次，最后一次 ${status.freezeLast || ''}，出口 ${status.freezeLastNode || '本机'}，点击查看记录`"
      style="cursor: pointer"
      @click="router.push('/logs?tab=freezes')"
    />
    <el-alert v-if="storeError" type="error" show-icon :closable="false" class="mb" :title="'凭据库写入失败：' + storeError" />
    <el-alert v-if="error" type="warning" show-icon :closable="false" class="mb" :title="error" />

    <div class="toolbar">
      <span class="muted">共 {{ visibleCards.length }} / {{ catalog.length }} 张卡片</span>
      <span style="flex: 1" />
      <el-popover placement="bottom-end" :width="260" trigger="click">
        <template #reference>
          <el-button size="small">自定义卡片</el-button>
        </template>
        <div class="picker">
          <el-checkbox-group v-model="visibleKeys">
            <el-checkbox v-for="card in catalog" :key="card.key" :value="card.key" class="picker-item">
              {{ card.label }}
            </el-checkbox>
          </el-checkbox-group>
          <div class="picker-footer">
            <el-button size="small" link @click="resetCards">恢复默认</el-button>
          </div>
        </div>
      </el-popover>
    </div>

    <div class="card-grid">
      <div v-for="card in visibleCards" :key="card.key" class="stat"
           :class="{ clickable: card.to }" @click="card.to && router.push(card.to)">
        <div class="stat-label">{{ card.label }}</div>
        <div class="stat-value" :class="{ warn: card.warn }" :style="card.small ? 'font-size: 16px' : ''">{{ card.value }}</div>
        <div v-if="card.sub" class="muted">{{ card.sub }}</div>
      </div>
    </div>

    <el-card shadow="never" class="mt">
      <template #header>
        <div class="toolbar" style="margin: 0">
          <span>请求趋势</span>
          <span style="flex: 1" />
          <el-radio-group v-model="range" size="small" class="range-switch" @change="load">
            <el-radio-button v-for="key in RANGE_KEYS" :key="key" :value="key">
              {{ RANGE_LABELS[key].replace('近 ', '') }}
            </el-radio-button>
          </el-radio-group>
          <el-button size="small" link @click="detailOpen = !detailOpen">
            {{ detailOpen ? '收起明细' : '明细' }}
          </el-button>
        </div>
      </template>
      <LineChart :points="series" :height="170" />
      <el-collapse-transition>
        <div v-show="detailOpen" class="detail">
          <el-table :data="seriesDesc" size="small" max-height="320" empty-text="这段时间没有数据">
            <el-table-column prop="at" label="时刻" width="140" />
            <el-table-column prop="requests" label="请求" width="90" />
            <el-table-column prop="errors" label="异常" width="90" />
            <el-table-column prop="timeouts" label="超时" width="90" />
            <el-table-column prop="flagged" label="疑似冻结" width="100" />
            <el-table-column label="平均延时" width="110">
              <template #default="{ row }">{{ row.avgMs || 0 }} ms</template>
            </el-table-column>
            <el-table-column label="最大延时" width="110">
              <template #default="{ row }">{{ row.maxMs || 0 }} ms</template>
            </el-table-column>
          </el-table>
        </div>
      </el-collapse-transition>
    </el-card>

    <el-row :gutter="12" class="mt">
      <el-col :md="14" :xs="24" class="chart-col">
        <el-card shadow="never">
          <template #header>
            <div class="card-head">
              <span>延时分位趋势</span>
              <span class="muted">单位毫秒，按档位估算</span>
            </div>
          </template>
          <LineChart :points="series" :series="latencySeries" :extra="latencyExtra" :height="170" />
        </el-card>
      </el-col>
      <el-col :md="10" :xs="24" class="chart-col">
        <el-card shadow="never">
          <template #header>
            <div class="card-head">
              <span>状态码分布</span>
              <span class="muted">{{ rangeLabel }}</span>
            </div>
          </template>
          <DonutChart :slices="statusSlices" :size="150" center-label="请求" empty-text="这段时间没有请求" />
        </el-card>
      </el-col>
    </el-row>

    <el-row :gutter="12">
      <el-col :md="12" :xs="24" class="chart-col">
        <el-card shadow="never">
          <template #header>
            <div class="card-head">
              <span>出口节点分布</span>
              <span class="muted">红色段为异常</span>
            </div>
          </template>
          <BarList :rows="nodeRows" unit=" 次" empty-text="这段时间没有请求" />
        </el-card>
      </el-col>
      <el-col :md="12" :xs="24" class="chart-col">
        <el-card shadow="never">
          <template #header>
            <div class="card-head">
              <span>异常原因分类</span>
              <span class="muted">{{ rangeLabel }}</span>
            </div>
          </template>
          <BarList :rows="outcomeRows" unit=" 次" color="#f56c6c" empty-text="这段时间没有异常" />
        </el-card>
      </el-col>
    </el-row>

    <el-row :gutter="12">
      <el-col :md="12" :xs="24" class="chart-col">
        <el-card shadow="never">
          <template #header>
            <div class="card-head">
              <span>学号 Top 12</span>
              <span class="muted">按请求数，红色段为异常</span>
            </div>
          </template>
          <BarList :rows="accountRows" unit=" 次" empty-text="这段时间没有请求" />
        </el-card>
      </el-col>
      <el-col :md="12" :xs="24" class="chart-col">
        <el-card shadow="never">
          <template #header>
            <div class="card-head">
              <span>目标 Top 12</span>
              <span class="muted">按请求数，红色段为异常</span>
            </div>
          </template>
          <BarList :rows="hostRows" unit=" 次" empty-text="这段时间没有请求" />
        </el-card>
      </el-col>
    </el-row>

    <el-card shadow="never" class="mt">
      <template #header>最近异常</template>
      <el-table :data="events.slice(0, 50)" size="small" empty-text="最近没有异常">
        <el-table-column prop="at" label="时间" width="90" />
        <el-table-column label="学号" width="130">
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
.picker-item { display: flex; margin: 0 0 6px; }
.picker-footer { border-top: 1px solid #ebeef5; padding-top: 8px; margin-top: 4px; text-align: right; }
.clickable { cursor: pointer; transition: border-color .15s, box-shadow .15s; }
.clickable:hover { border-color: #409eff; box-shadow: 0 2px 8px rgba(64, 158, 255, .15); }
/* 七个跨度在窄屏放不下一行，允许换行，不要横向滚动条 */
.range-switch { flex-wrap: wrap; }
.detail { margin-top: 12px; }
/* 栅格折行时（窄屏）上下留白，横排时只在卡片下方留一段 */
.chart-col { margin-bottom: 12px; }
.card-head { display: flex; align-items: baseline; justify-content: space-between; gap: 12px; }
</style>
