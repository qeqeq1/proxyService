<script setup>
import { computed, ref, watch } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from '../api'
import CopyText from '../components/CopyText.vue'

const route = useRoute()
const router = useRouter()
const keyword = ref(String(route.query.q || ''))
const sessions = ref([])
const nodes = ref([])
const requests = ref([])
const events = ref([])
const historyLogs = ref([])
const loading = ref(false)
const error = ref('')

async function load() {
  loading.value = true
  try {
    const query = keyword.value.trim()
    const [s, n, r, m, h] = await Promise.all([
      api.sessions(),
      api.nodes(),
      api.requests(200),
      api.metrics('1h'),
      query ? api.searchRequests({ q: query, limit: 200 }) : Promise.resolve({ records: [] })
    ])
    sessions.value = s.sessions || []
    nodes.value = n.nodes || []
    requests.value = r.requests || []
    events.value = m.events || []
    historyLogs.value = h.records || []
    error.value = ''
  } catch (e) {
    error.value = e.message
  } finally {
    loading.value = false
  }
}

load()

watch(() => route.query.q, (value) => {
  keyword.value = String(value || '')
  load()
})

function hit(value) {
  const key = keyword.value.trim().toLowerCase()
  return key !== '' && String(value || '').toLowerCase().includes(key)
}

const matchedSessions = computed(() => sessions.value.filter((row) =>
  hit(row.account) || hit(row.id) || hit(row.remoteIp) || hit(row.userAgent)))

const matchedNodes = computed(() => nodes.value.filter((row) =>
  hit(row.id) || hit(row.name) || hit(row.publicIp) || hit(row.version)))

// 日志部分走历史库，覆盖最近 7 天，不只内存里的 200 条。
const matchedLogs = computed(() => historyLogs.value)

const total = computed(() => matchedSessions.value.length + matchedNodes.value.length + matchedLogs.value.length)

function submit() {
  router.replace({ path: '/search', query: { q: keyword.value.trim() } })
}
</script>

<template>
  <div class="page">
    <div class="toolbar">
      <el-input v-model="keyword" placeholder="学号、会话、IP、节点、路径或错误文本" clearable style="width: 360px" @keyup.enter="submit" />
      <el-button type="primary" @click="submit">搜索</el-button>
      <span class="muted">共 {{ total }} 条匹配</span>
      <span style="flex: 1" />
      <el-button link @click="load">重新加载</el-button>
    </div>

    <el-alert v-if="error" type="warning" show-icon :closable="false" class="mb" :title="error" />

    <el-card shadow="never" class="mb">
      <template #header>会话 {{ matchedSessions.length }}</template>
      <el-table :data="matchedSessions" size="small" empty-text="没有匹配的会话">
        <el-table-column label="学号" width="140">
          <template #default="{ row }">
            <span v-if="row.account" class="link" @click="router.push({ path: '/logs', query: { q: row.account } })">{{ row.account }}</span>
            <span v-else>—</span>
          </template>
        </el-table-column>
        <el-table-column label="会话" width="170">
          <template #default="{ row }"><CopyText :text="row.id" /></template>
        </el-table-column>
        <el-table-column prop="remoteIp" label="来源 IP" width="140" />
        <el-table-column prop="userAgent" label="UA" min-width="260" show-overflow-tooltip />
        <el-table-column label="空闲" width="90">
          <template #default="{ row }">{{ row.idleSeconds }} 秒</template>
        </el-table-column>
      </el-table>
    </el-card>

    <el-card shadow="never" class="mb">
      <template #header>节点 {{ matchedNodes.length }}</template>
      <el-table :data="matchedNodes" size="small" empty-text="没有匹配的节点">
        <el-table-column label="节点" width="150">
          <template #default="{ row }"><CopyText :text="row.id" /></template>
        </el-table-column>
        <el-table-column prop="name" label="名称" width="140" />
        <el-table-column label="出口 IP" width="150">
          <template #default="{ row }"><CopyText v-if="row.publicIp" :text="row.publicIp" /></template>
        </el-table-column>
        <el-table-column prop="version" label="版本" width="110" />
        <el-table-column label="状态" width="110">
          <template #default="{ row }">
            {{ !row.enabled ? '已禁用' : (!row.online ? '未上线' : (!row.tunnel ? '隧道断开' : '正常')) }}
          </template>
        </el-table-column>
      </el-table>
    </el-card>

    <el-card shadow="never">
      <template #header>
        历史日志 {{ matchedLogs.length }}
        <span class="muted" style="font-weight: normal">保留最近 7 天</span>
      </template>
      <el-table :data="matchedLogs" size="small" empty-text="没有匹配的日志">
        <el-table-column prop="at" label="时间" width="90" />
        <el-table-column prop="host" label="目标" min-width="170" show-overflow-tooltip />
        <el-table-column prop="path" label="路径" min-width="220" show-overflow-tooltip>
          <template #default="{ row }"><span class="mono">{{ row.path }}</span></template>
        </el-table-column>
        <el-table-column label="出口" width="110">
          <template #default="{ row }">{{ row.node || '本机' }}</template>
        </el-table-column>
        <el-table-column label="状态" width="80">
          <template #default="{ row }">{{ row.status || '—' }}</template>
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
.link { color: #409eff; cursor: pointer; }
.link:hover { text-decoration: underline; }
</style>
