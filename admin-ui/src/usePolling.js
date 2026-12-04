import { inject, onMounted, onUnmounted, watch } from 'vue'

// 页面打开时拉一次，之后按间隔刷新；顶栏的刷新按钮会触发同一个函数。
export function usePolling(fn, interval = 5000) {
  const tick = inject('refresh', null)
  let timer = null

  // 标签页在后台时不轮询，切回来立刻补一次，避免挂着几个后台标签一直拉数据。
  function start() {
    if (timer) return
    timer = setInterval(() => {
      if (!document.hidden) fn()
    }, interval)
  }

  function stop() {
    if (!timer) return
    clearInterval(timer)
    timer = null
  }

  function onVisibility() {
    if (document.hidden) {
      stop()
    } else {
      fn()
      start()
    }
  }

  onMounted(() => {
    fn()
    start()
    document.addEventListener('visibilitychange', onVisibility)
  })
  onUnmounted(() => {
    stop()
    document.removeEventListener('visibilitychange', onVisibility)
  })
  if (tick) {
    watch(tick, () => fn())
  }
}
