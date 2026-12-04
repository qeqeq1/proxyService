<script setup>
import { onMounted, reactive, ref } from 'vue'
import { ElMessage, ElMessageBox } from 'element-plus'
import { api } from '../api'

const form = reactive({
  publicUrl: '',
  updateDownloadPrefix: '',
  multiExit: false,
  failClosed: true,
  rateLimit: 0,
  maxInFlight: 0,
  accountRate: 0,
  accountBurst: 0,
  nodeRate: 0,
  nodeBurst: 0,
  queueMaxWaitMs: 0
})
const readOnly = ref({})
const credential = reactive({ currentPassword: '', username: '', password: '' })
const update = ref({ current: '', latest: '', hasUpdate: false, publishedAt: '', notes: '', error: '' })
const checking = ref(false)
const applying = ref('')
const error = ref('')

async function load() {
  try {
    const data = await api.settings()
    form.publicUrl = data.publicUrl || ''
    form.updateDownloadPrefix = data.updateDownloadPrefix || ''
    form.multiExit = !!data.multiExit
    form.failClosed = data.failClosed !== false
    form.rateLimit = data.rateLimit || 0
    form.maxInFlight = data.maxInFlight || 0
    form.accountRate = data.accountRate || 0
    form.accountBurst = data.accountBurst || 0
    form.nodeRate = data.nodeRate || 0
    form.nodeBurst = data.nodeBurst || 0
    form.queueMaxWaitMs = data.queueMaxWaitMs || 0
    readOnly.value = data.readOnly || {}
    update.value = (await api.update()) || {}
    error.value = ''
  } catch (e) {
    error.value = e.message
  }
}

onMounted(load)

async function save(payload, label) {
  try {
    await api.saveSettings(payload)
    ElMessage.success(`${label}已保存`)
    load()
  } catch (e) {
    ElMessage.error(e.message)
  }
}

async function checkUpdate() {
  checking.value = true
  try {
    update.value = await api.checkUpdate()
    if (update.value.error) ElMessage.warning(update.value.error)
    else if (update.value.hasUpdate) ElMessage.success(`发现新版本 ${update.value.latest}`)
    else ElMessage.success('已经是最新版本')
  } catch (e) {
    ElMessage.error(e.message)
  } finally {
    checking.value = false
  }
}

async function applyUpdate(target) {
  const label = target === 'controller' ? 'controller' : 'agent 包'
  try {
    await ElMessageBox.confirm(`确认更新${label}到 ${update.value.latest || '最新版本'}？更新期间服务可能短暂不可用。`, '确认更新', { type: 'warning' })
  } catch {
    return
  }
  applying.value = target
  try {
    const result = await api.applyUpdate(target, update.value.latest)
    ElMessage.success(result.message || '已更新')
  } catch (e) {
    // controller 更新会重启进程，请求可能直接断开，不当成失败处理。
    ElMessage.warning(target === 'controller' ? '已提交，服务可能正在重启' : e.message)
  } finally {
    applying.value = ''
  }
}

async function saveCredentials() {
  try {
    const result = await api.saveCredentials({ ...credential })
    ElMessage.success(result.message || '已更新，请重新登录')
    setTimeout(() => (window.location.href = '/__admin__/login'), 800)
  } catch (e) {
    ElMessage.error(e.message)
  }
}
</script>

<template>
  <div class="page">
    <el-alert v-if="error" type="warning" show-icon :closable="false" class="mb" :title="error" />

    <el-card shadow="never" class="mb">
      <template #header>基础</template>
      <el-form label-width="180px" style="max-width: 720px">
        <el-form-item label="对外地址">
          <el-input v-model="form.publicUrl" placeholder="https://proxy.example.com" />
          <div class="muted">生成 agent 一键安装命令时使用</div>
        </el-form-item>
        <el-form-item label="更新下载前缀">
          <el-input v-model="form.updateDownloadPrefix" placeholder="https://gh-proxy.com" />
          <div class="muted">国内服务器访问 GitHub 容易超时，填镜像前缀；留空直连</div>
        </el-form-item>
        <el-form-item label="多出口派发">
          <el-switch v-model="form.multiExit" @change="save({ multiExit: form.multiExit }, '多出口')" />
          <span class="muted" style="margin-left: 10px">关闭时所有请求由本机直连</span>
        </el-form-item>
        <el-form-item label="无节点时拒绝请求">
          <el-switch v-model="form.failClosed" @change="save({ failClosed: form.failClosed }, '拒绝策略')" />
          <span class="muted" style="margin-left: 10px">打开后没有可用出口直接 503，不退回本机</span>
        </el-form-item>
        <el-form-item>
          <el-button type="primary" @click="save({ publicUrl: form.publicUrl, updateDownloadPrefix: form.updateDownloadPrefix }, '基础设置')">
            保存
          </el-button>
        </el-form-item>
      </el-form>
    </el-card>

    <el-card shadow="never" class="mb">
      <template #header>限流与运行参数</template>
      <el-form label-width="180px" style="max-width: 900px">
        <div class="grid">
          <el-form-item label="会话限流（次/分）"><el-input-number v-model="form.rateLimit" :min="0" :max="100000" /></el-form-item>
          <el-form-item label="全局并发"><el-input-number v-model="form.maxInFlight" :min="0" :max="4096" /></el-form-item>
          <el-form-item label="学号限流（次/秒）"><el-input-number v-model="form.accountRate" :min="0" :max="1000" /></el-form-item>
          <el-form-item label="学号突发"><el-input-number v-model="form.accountBurst" :min="0" :max="10000" /></el-form-item>
          <el-form-item label="节点限流（次/秒）"><el-input-number v-model="form.nodeRate" :min="0" :max="1000" /></el-form-item>
          <el-form-item label="节点突发"><el-input-number v-model="form.nodeBurst" :min="0" :max="10000" /></el-form-item>
          <el-form-item label="排队上限（毫秒）"><el-input-number v-model="form.queueMaxWaitMs" :min="0" :max="300000" /></el-form-item>
        </div>
        <el-form-item>
          <el-button type="primary" @click="save({ rateLimit: form.rateLimit, maxInFlight: form.maxInFlight, accountRate: form.accountRate, accountBurst: form.accountBurst, nodeRate: form.nodeRate, nodeBurst: form.nodeBurst, queueMaxWaitMs: form.queueMaxWaitMs }, '运行参数')">
            保存运行参数
          </el-button>
        </el-form-item>
      </el-form>
    </el-card>

    <el-card shadow="never" class="mb">
      <template #header>启动参数（只读）</template>
      <el-descriptions :column="3" size="small" border>
        <el-descriptions-item label="会话有效期">{{ readOnly.sessionTtl || '-' }}</el-descriptions-item>
        <el-descriptions-item label="凭据有效期">{{ readOnly.credentialTtl || '-' }}</el-descriptions-item>
        <el-descriptions-item label="排队上限">{{ readOnly.queueMaxWait || '-' }}</el-descriptions-item>
        <el-descriptions-item label="配置文件">{{ readOnly.configPath || '-' }}</el-descriptions-item>
      </el-descriptions>
    </el-card>

    <el-card shadow="never" class="mb">
      <template #header>
        <div class="toolbar" style="margin: 0">
          <span>版本与更新</span>
          <span style="flex: 1" />
          <el-button size="small" :loading="checking" @click="checkUpdate">检查更新</el-button>
        </div>
      </template>
      <el-descriptions :column="3" size="small" border>
        <el-descriptions-item label="当前版本">{{ update.current || readOnly.version || '-' }}</el-descriptions-item>
        <el-descriptions-item label="最新版本">{{ update.latest || '尚未检查' }}</el-descriptions-item>
        <el-descriptions-item label="发布时间">{{ update.publishedAt || '-' }}</el-descriptions-item>
      </el-descriptions>
      <div class="toolbar" style="margin-top: 12px">
        <el-button :disabled="!update.hasUpdate" :loading="applying === 'agent'" @click="applyUpdate('agent')">更新 agent 包</el-button>
        <el-button type="primary" :disabled="!update.hasUpdate" :loading="applying === 'controller'" @click="applyUpdate('controller')">更新 controller</el-button>
        <span class="muted">更新会下载 GitHub 产物并校验签名，controller 更新完成后服务会重启</span>
      </div>
    </el-card>

    <el-card shadow="never">
      <template #header>修改后台账号密码</template>
      <el-form label-width="120px" style="max-width: 520px">
        <el-form-item label="当前密码"><el-input v-model="credential.currentPassword" type="password" show-password /></el-form-item>
        <el-form-item label="新账号"><el-input v-model="credential.username" placeholder="留空不改" /></el-form-item>
        <el-form-item label="新密码"><el-input v-model="credential.password" type="password" show-password placeholder="至少 8 位" /></el-form-item>
        <el-form-item>
          <el-button type="danger" @click="saveCredentials">更新并重新登录</el-button>
        </el-form-item>
      </el-form>
    </el-card>
  </div>
</template>

<style scoped>
.mb { margin-bottom: 12px; }
.grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(300px, 1fr)); gap: 0 16px; }
</style>
