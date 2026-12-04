<script setup>
import { computed, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import { ElMessage, ElMessageBox } from 'element-plus'
import { api } from '../api'
import { usePolling } from '../usePolling'
import CopyText from '../components/CopyText.vue'

const router = useRouter()
const rows = ref([])
const total = ref(0)
const page = ref(1)
const pageSize = ref(20)
const keyword = ref('')
const onlyLogged = ref(false)
const sort = ref({ prop: '', order: '' })
const error = ref('')
const loading = ref(false)

// 过滤、排序、分页全部在服务端做，前端只拿当前这一页。
async function load() {
  loading.value = true
  try {
    const data = await api.sessions({
      page: page.value,
      pageSize: pageSize.value,
      q: keyword.value.trim(),
      onlyLogged: onlyLogged.value ? '1' : '0',
      sort: sort.value.prop,
      order: sort.value.order === 'ascending' ? 'asc' : sort.value.order === 'descending' ? 'desc' : ''
    })
    rows.value = data.sessions || []
    total.value = data.total ?? rows.value.length
    error.value = ''
  } catch (e) {
    error.value = e.message
  } finally {
    loading.value = false
  }
}

usePolling(load, 10000)

// 条件变化时回到第一页，避免停在一个没有数据的页码上。
watch([keyword, onlyLogged, pageSize, sort], () => {
  page.value = 1
  load()
}, { deep: true })

watch(page, load)

function handleSort({ prop, order }) {
  sort.value = { prop: prop || '', order: order || '' }
}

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

const summary = computed(() => `共 ${total.value} 条`)
</script>

<template>
  <div class="page">
    <el-alert v-if="error" type="warning" show-icon :closable="false" class="mb" :title="error" />
    <div class="toolbar">
      <el-input v-model="keyword" placeholder="按学号、会话、IP 或 UA 过滤" clearable style="width: 300px" />
      <el-switch v-model="onlyLogged" active-text="只看已登录" />
      <span class="muted">{{ summary }}</span>
      <span style="flex: 1" />
      <el-button @click="purge">清理空闲</el-button>
    </div>

    <el-card shadow="never">
      <el-table v-loading="loading" :data="rows" size="small" empty-text="没有匹配的会话" @sort-change="handleSort">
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
          :total="total"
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
