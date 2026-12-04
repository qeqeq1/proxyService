<script setup>
import { onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { api } from './api'

const route = useRoute()
const version = ref('-')
const menu = [
  { path: '/dashboard', label: '仪表盘' },
  { path: '/nodes', label: '节点' },
  { path: '/sessions', label: '会话' },
  { path: '/logs', label: '日志' },
  { path: '/policy', label: '白名单' },
  { path: '/settings', label: '设置' }
]

onMounted(async () => {
  try {
    const status = await api.status()
    version.value = status.version || '-'
  } catch {
    version.value = '-'
  }
})
</script>

<template>
  <el-container class="layout">
    <el-aside width="200px" class="aside">
      <div class="brand">NJUST 代理</div>
      <el-menu :default-active="route.path" router class="menu">
        <el-menu-item v-for="item in menu" :key="item.path" :index="item.path">
          {{ item.label }}
        </el-menu-item>
      </el-menu>
    </el-aside>
    <el-container>
      <el-header class="header">
        <span class="title">{{ route.meta.title }}</span>
        <span class="spacer" />
        <el-tag size="small" type="info">{{ version }}</el-tag>
        <el-button link type="primary" @click="location.href = '/__admin__/logout'">退出</el-button>
      </el-header>
      <el-main class="main">
        <router-view />
      </el-main>
    </el-container>
  </el-container>
</template>

<style scoped>
.layout { height: 100%; }
.aside { background: #fff; border-right: 1px solid #e4e7ed; }
.brand { height: 56px; display: flex; align-items: center; padding: 0 18px; font-weight: 600; color: #303133; }
.menu { border-right: none; }
.header { display: flex; align-items: center; gap: 10px; background: #fff; border-bottom: 1px solid #e4e7ed; }
.title { font-weight: 600; }
.spacer { flex: 1; }
.main { padding: 0; overflow: auto; }
</style>
