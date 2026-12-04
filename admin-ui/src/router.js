import { createRouter, createWebHashHistory } from 'vue-router'

const routes = [
  { path: '/', redirect: '/dashboard' },
  { path: '/login', component: () => import('./views/Login.vue'), meta: { title: '登录', plain: true } },
  { path: '/dashboard', component: () => import('./views/Dashboard.vue'), meta: { title: '仪表盘' } },
  { path: '/nodes', component: () => import('./views/Nodes.vue'), meta: { title: '节点' } },
  { path: '/sessions', component: () => import('./views/Sessions.vue'), meta: { title: '会话' } },
  { path: '/logs', component: () => import('./views/Logs.vue'), meta: { title: '日志' } },
  { path: '/policy', component: () => import('./views/Policy.vue'), meta: { title: '白名单' } },
  { path: '/settings', component: () => import('./views/Settings.vue'), meta: { title: '设置' } },
  { path: '/search', component: () => import('./views/Search.vue'), meta: { title: '搜索' } }
]

// Hash 路由：服务端只提供一个入口，不需要为每个页面配置回退规则。
export default createRouter({ history: createWebHashHistory(), routes })
