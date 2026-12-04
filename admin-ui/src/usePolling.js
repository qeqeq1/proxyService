import { onMounted, onUnmounted } from 'vue'

// 页面打开时拉一次，之后按间隔刷新；页面卸载时自动停。
export function usePolling(fn, interval = 5000) {
  let timer = null
  onMounted(() => {
    fn()
    timer = setInterval(fn, interval)
  })
  onUnmounted(() => {
    if (timer) clearInterval(timer)
  })
}
