<script setup>
import { reactive, ref } from 'vue'
import { useRouter } from 'vue-router'
import { api } from '../api'

const router = useRouter()
const form = reactive({ username: '', password: '' })
const loading = ref(false)
const error = ref('')

async function submit() {
  if (!form.username || !form.password) {
    error.value = '请输入账号和密码'
    return
  }
  loading.value = true
  error.value = ''
  try {
    await api.login(form.username, form.password)
    router.replace('/dashboard')
  } catch (e) {
    error.value = e.message
  } finally {
    loading.value = false
  }
}
</script>

<template>
  <div class="login-wrap">
    <div class="login-card">
      <h1>NJUST 代理后台</h1>
      <p class="muted">用后台账号登录</p>
      <el-form @submit.prevent="submit">
        <el-form-item>
          <el-input v-model="form.username" placeholder="账号" size="large" autocomplete="username" />
        </el-form-item>
        <el-form-item>
          <el-input v-model="form.password" type="password" placeholder="密码" size="large" show-password
                    autocomplete="current-password" @keyup.enter="submit" />
        </el-form-item>
        <el-alert v-if="error" type="error" :closable="false" class="mb" :title="error" />
        <el-button type="primary" size="large" style="width: 100%" :loading="loading" @click="submit">登录</el-button>
      </el-form>
    </div>
  </div>
</template>

<style scoped>
.login-wrap { height: 100%; display: flex; align-items: center; justify-content: center; background: var(--el-bg-color-page); }
.login-card { width: 340px; background: #fff; border: 1px solid #e4e7ed; border-radius: 10px; padding: 28px 24px; }
h1 { font-size: 18px; margin: 0 0 4px; }
.muted { color: #909399; margin: 0 0 18px; font-size: 13px; }
.mb { margin-bottom: 12px; }
</style>
