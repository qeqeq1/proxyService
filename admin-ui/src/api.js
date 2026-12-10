// 所有接口都在同一个源、同一个前缀下，不带跨域问题。
async function get(path) {
  const res = await fetch('/__admin__/api/' + path, { credentials: 'same-origin' })
  if (res.status === 401) {
    location.hash = '#/login'
    throw new Error('登录已失效，请重新登录')
  }
  if (!res.ok) {
    const body = await res.json().catch(() => ({}))
    throw new Error(body.error || res.statusText)
  }
  return res.json()
}

async function post(path, payload) {
  const res = await fetch('/__admin__/api/' + path, {
    method: 'POST',
    credentials: 'same-origin',
    headers: { 'Content-Type': 'application/json' },
    body: payload === undefined ? undefined : JSON.stringify(payload)
  })
  if (res.status === 401) {
    location.hash = '#/login'
    throw new Error('登录已失效，请重新登录')
  }
  const body = await res.json().catch(() => ({}))
  if (!res.ok) throw new Error(body.error || res.statusText)
  return body
}

export const api = {
  status: () => get('status'),
  sessions: (params = {}) => get('sessions?' + new URLSearchParams(params).toString()),
  metrics: (range) => get('metrics?range=' + encodeURIComponent(range)),
  insights: (range) => get('insights?range=' + encodeURIComponent(range)),
  nodes: () => get('nodes'),
  requests: (limit = 30) => get('requests?limit=' + limit),
  searchRequests: (params) => get('requests/search?' + new URLSearchParams(params).toString()),
  freezes: () => get('freezes'),
  allowlist: () => get('allowlist'),
  settings: () => get('settings'),
  system: () => get('system'),
  update: () => get('update'),
  login: (username, password) => post('login', { username, password }),

  kick: (id) => post('kick?id=' + encodeURIComponent(id)),
  purge: (older) => post('purge?older=' + encodeURIComponent(older)),
  nodeAction: (action, id, extra = {}) => post('nodes/action', { action, id, ...extra }),
  allowlistAction: (action, value) => post('allowlist', { action, value }),
  saveSettings: (payload) => post('settings', payload),
  clearFreezes: () => post('freezes'),
  saveCredentials: (payload) => post('credentials', payload),
  checkUpdate: () => post('update/check'),
  applyUpdate: (target, expected) => post('update/apply', { target, expected })
}
