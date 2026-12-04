import { inject, onMounted, onUnmounted, watch } from 'vue'

// 页面打开时拉一次，之后按间隔刷新；顶栏的刷新按钮会触发同一个函数。
export function usePolling(fn, interval = 5000) {
  const tick = inject('refresh', null)
  let timer = null

  onMounted(() => {
    fn()
    timer = setInterval(fn, interval)
  })
  onUnmounted(() => {
    if (timer) clearInterval(timer)
  })
  if (tick) {
    watch(tick, () => fn())
  }
}
