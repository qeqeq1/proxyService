<script setup>
import { computed, onMounted, onUnmounted, provide, ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { api } from './api'

const route = useRoute()
const router = useRouter()
const version = ref('-')
const refreshTick = ref(0)
const navOpen = ref(false)
const isMobile = ref(false)
const keyword = ref('')
const dark = ref(localStorage.getItem('admin.theme') === 'dark')

// 各页面的 usePolling 会监听这个计数，点刷新时立即重新拉取。
provide('refresh', refreshTick)

const menu = [
  { path: '/dashboard', label: '仪表盘' },
  { path: '/nodes', label: '节点' },
  { path: '/sessions', label: '会话' },
  { path: '/logs', label: '日志' },
  { path: '/policy', label: '白名单' },
  { path: '/settings', label: '设置' }
]

const isLogin = computed(() => route.meta.plain === true)

// 模板里不能直接引用 location，必须包一层。
function logout() {
  window.location.href = '/__admin__/logout'
}

function toggleTheme() {
  dark.value = !dark.value
  localStorage.setItem('admin.theme', dark.value ? 'dark' : 'light')
  applyTheme()
}

function applyTheme() {
  document.documentElement.classList.toggle('dark', dark.value)
}

function refresh() {
  refreshTick.value++
}

function search() {
  const q = keyword.value.trim()
  if (!q) return
  router.push({ path: '/search', query: { q } })
  navOpen.value = false
}

function onResize() {
  isMobile.value = window.innerWidth < 900
}

onMounted(async () => {
  applyTheme()
  onResize()
  window.addEventListener('resize', onResize)
  if (isLogin.value) return
  try {
    const status = await api.status()
    version.value = status.version || '-'
  } catch {
    router.replace('/login')
  }
})

onUnmounted(() => window.removeEventListener('resize', onResize))
</script>

<template>
  <router-view v-if="isLogin" />
  <el-container v-else class="layout">
    <el-aside v-if="!isMobile" width="200px" class="aside">
      <div class="brand">NJUST 代理</div>
      <el-menu :default-active="route.path" router class="menu">
        <el-menu-item v-for="item in menu" :key="item.path" :index="item.path">{{ item.label }}</el-menu-item>
      </el-menu>
    </el-aside>

    <el-drawer v-else v-model="navOpen" direction="ltr" size="200px" :with-header="false">
      <div class="brand">NJUST 代理</div>
      <el-menu :default-active="route.path" router @select="navOpen = false">
        <el-menu-item v-for="item in menu" :key="item.path" :index="item.path">{{ item.label }}</el-menu-item>
      </el-menu>
    </el-drawer>

    <el-container>
      <el-header class="header">
        <el-button v-if="isMobile" link @click="navOpen = true">菜单</el-button>
        <span class="title">{{ route.meta.title }}</span>
        <el-input
          v-model="keyword"
          class="search"
          size="small"
          placeholder="搜索学号、会话、节点、路径"
          clearable
          @keyup.enter="search"
        />
        <span class="spacer" />
        <el-button link @click="refresh">刷新</el-button>
        <el-button link @click="toggleTheme">{{ dark ? '浅色' : '深色' }}</el-button>
        <el-tag size="small" type="info">{{ version }}</el-tag>
        <el-button link type="primary" @click="logout">退出</el-button>
      </el-header>
      <el-main class="main">
        <router-view />
      </el-main>
    </el-container>
  </el-container>
</template>

<style scoped>
.layout { height: 100%; }
.aside { background: var(--el-bg-color); border-right: 1px solid var(--el-border-color-light); }
.brand { height: 56px; display: flex; align-items: center; padding: 0 18px; font-weight: 600; color: var(--el-text-color-primary); }
.menu { border-right: none; }
.header { display: flex; align-items: center; gap: 10px; background: var(--el-bg-color); border-bottom: 1px solid var(--el-border-color-light); }
.title { font-weight: 600; }
.spacer { flex: 1; }
.search { width: 260px; }
.main { padding: 0; overflow: auto; }
@media (max-width: 900px) {
  .title { display: none; }
  .search { width: 140px; }
}
</style>
