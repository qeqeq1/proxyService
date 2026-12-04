<script setup>
import { computed, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import { api } from '../api'
import CopyText from '../components/CopyText.vue'
import { usePolling } from '../usePolling'

const rows = ref([])
const keyword = ref('')
const onlyLogged = ref(false)
const error = ref('')
const router = useRouter()

async function load() {
  try {
    const data = await api.sessions()
    rows.value = data.sessions || []
    error.value = ''
  } catch (e) {
    error.value = e.message
  }
}

// 会话列表数据量随人数增长，刷新间隔比别的页面长一些。
usePolling(load, 10000)

const page = ref(1)
const pageSize = ref(50)

const filtered = computed(() => {
  const key = keyword.value.trim().toLowerCase()
  return rows.value.filter((row) => {
    if (onlyLogged.value && !row.hasLogin) return false
    if (!key) return true
    return [row.account, row.id, row.remoteIp, row.userAgent].some((v) => (v || '').toLowerCase().includes(key))
  })
})

const sortState = ref({ prop: '', order: '' })

// 排序作用于全部筛选结果，而不是当前页，避免「只排了 50 条」的错觉。
const sorted = computed(() => {
  const rows = [...filtered.value]
  const { prop, order } = sortState.value
  if (!prop || !order) return rows
  const direction = order === 'ascending' ? 1 : -1
  rows.sort((a, b) => {
    const left = a[prop] ?? 0
    const right = b[prop] ?? 0
    if (left === right) return 0
    return left > right ? direction : -direction
  })
  return rows
})

const paged = computed(() => {
  const start = (page.value - 1) * pageSize.value
  return sorted.value.slice(start, start + pageSize.value)
})

function handleSort({ prop, order }) {
  sortState.value = { prop: prop || '', order: order || '' }
  page.value = 1
}

watch([filtered, pageSize], () => {
  const max = Math.max(1, Math.ceil(filtered.value.length / pageSize.value))
  if (page.value > max) page.value = 1
})

async function kick(row) {
  try {
    await ElMessageBox.confirm(`踢出会话 ${row.id}？该用户下次请求会重新登录。`, '踢出会话', { type: 'warning' })
  } catch {
    return
  }
  try {
    await api.kick(row.id)
    ElMessage.success('已踢出')
    load()
  } catch (e) {
    ElMessage.error(e.message)
  }
}

async function purge() {
  try {
    await ElMessageBox.confirm('清理空闲会话与凭据？默认清理 30 分钟以上未访问的。', '清理', { type: 'warning' })
  } catch {
    return
  }
  try {
    const result = await api.purge('30m')
    ElMessage.success(`已清理 ${result.purged ?? 0} 条`)
    load()
  } catch (e) {
    ElMessage.error(e.message)
  }
}

function idle(seconds) {
  if (seconds < 60) return `${seconds} 秒`
  if (seconds < 3600) return `${Math.floor(seconds / 60)} 分`
  return `${Math.floor(seconds / 3600)} 小时`
}
</script>

<template>
  <div class="page">
    <el-alert v-if="error" type="warning" show-icon :closable="false" class="mb" :title="error" />
    <div class="toolbar">
      <el-input v-model="keyword" placeholder="按学号、会话、IP 或 UA 过滤" clearable style="width: 300px" />
      <el-switch v-model="onlyLogged" active-text="只看已登录" />
      <span style="flex: 1" />
      <el-button @click="purge">清理空闲</el-button>
    </div>

    <el-card shadow="never">
      <el-table :data="paged" size="small" empty-text="没有匹配的会话" @sort-change="handleSort">
        <el-table-column label="学号 / 会话" width="180">
          <template #default="{ row }">
            <div v-if="row.account" class="link" @click="router.push({ path: '/logs', query: { q: row.account } })">{{ row.account }}</div>
            <div v-else>—</div>
            <div class="muted"><CopyText :text="row.id" class="mono" /></div>
          </template>
        </el-table-column>
        <el-table-column prop="remoteIp" label="来源 IP" width="130" />
        <el-table-column prop="userAgent" label="UA" min-width="260" show-overflow-tooltip>
          <template #default="{ row }"><span class="muted">{{ row.userAgent || '—' }}</span></template>
        </el-table-column>
        <el-table-column label="空闲" width="90" prop="idleSeconds" sortable="custom">
          <template #default="{ row }">{{ idle(row.idleSeconds || 0) }}</template>
        </el-table-column>
        <el-table-column label="Cookie" width="80" prop="cookies" sortable="custom">
          <template #default="{ row }">{{ row.cookies }}</template>
        </el-table-column>
        <el-table-column label="状态" width="110">
          <template #default="{ row }">
            <el-tag v-if="row.dormant" size="small" type="info">仅凭据库</el-tag>
            <el-tag v-else-if="row.hasLogin" size="small" type="success">已登录</el-tag>
            <el-tag v-else size="small" type="warning">未登录</el-tag>
          </template>
        </el-table-column>
        <el-table-column prop="requests" label="请求" width="80" sortable="custom" />
        <el-table-column label="凭据到期" width="110">
          <template #default="{ row }">{{ row.expiresIn || '—' }}</template>
        </el-table-column>
        <el-table-column label="操作" width="90" fixed="right">
          <template #default="{ row }">
            <el-button size="small" link type="danger" @click="kick(row)">踢出</el-button>
          </template>
        </el-table-column>
      </el-table>
      <div class="pager">
        <el-pagination
          v-model:current-page="page"
          v-model:page-size="pageSize"
          :page-sizes="[20, 50, 100, 200]"
          :total="filtered.length"
          layout="total, sizes, prev, pager, next"
          background
          small
        />
      </div>
    </el-card>
  </div>
</template>

<style scoped>
.mb { margin-bottom: 12px; }
.link { color: #409eff; cursor: pointer; }
.link:hover { text-decoration: underline; }
.pager { display: flex; justify-content: flex-end; margin-top: 12px; }
</style>
