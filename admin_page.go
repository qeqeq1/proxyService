package main

// 后台页面。样式来自 Tabler（assets/admin 下，编译时嵌入），交互用原生 JS，
// 不引前端框架——单二进制部署，内网也能打开。
const adminPageHTML = `<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>NJUST 代理后台</title>
<link rel="stylesheet" href="/__admin__/assets/tabler.min.css">
<style>
  .metric { font-size: 26px; font-weight: 600; line-height: 1.2; }
  .metric.warn { color: #d63939; }
  .metric-sub { font-size: 12px; color: #6c7a91; }
  .node-num { width: 72px; padding: 2px 6px; }
  .node-name { width: 140px; padding: 2px 6px; }
  .chart-wrap { position: relative; }
  .chart-tip { position: absolute; display: none; z-index: 20; pointer-events: none;
    background: rgba(28, 36, 50, 0.94); color: #fff; border-radius: 6px; padding: 6px 9px;
    font-size: 12px; line-height: 1.6; white-space: nowrap; box-shadow: 0 2px 10px rgba(0,0,0,0.25); }
  .chart-tip-time { color: #aeb9c9; margin-bottom: 2px; }
  .chart-tip .swatch { display: inline-block; width: 10px; height: 3px; border-radius: 2px;
    vertical-align: middle; margin-right: 5px; }
  .ua-cell { max-width: 420px; }
  /* 默认展开：UA 里的版本号在末尾，省略了就看不出来。收起是可选操作。 */
  .ua-text { display: block; white-space: normal; word-break: break-all; cursor: pointer; line-height: 1.35; }
  .ua-text.collapsed { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .mono { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12px; }
  .table-tight td, .table-tight th { padding: .45rem .5rem; }
  .token-box { display: none; font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
               font-size: 12px; word-break: break-all; }
</style>
</head>
<body>
<div class="page">
  <header class="navbar navbar-expand-md d-print-none">
    <div class="container-xl">
      <div class="navbar-brand pe-3">
        NJUST 代理后台
        <span class="badge bg-blue-lt ms-2" id="versionBadge">-</span>
      </div>
      <div class="navbar-nav flex-row order-md-last align-items-center">
        <div class="nav-item d-none d-md-block me-3 text-secondary small" id="updated"></div>
        <div class="nav-item">
          <a class="btn btn-sm btn-outline-secondary" href="/__admin__/logout">退出登录</a>
        </div>
      </div>
    </div>
  </header>

  <div class="page-wrapper">
    <div class="container-xl pt-3" id="freezeBannerWrap" style="display:none">
      <div class="alert alert-danger mb-0" id="freezeBanner"></div>
    </div>
    <div class="page-header d-print-none">
      <div class="container-xl">
        <ul class="nav nav-tabs" id="mainTabs">
          <li class="nav-item"><a class="nav-link active" href="#dashboard" data-page="dashboard">仪表盘</a></li>
          <li class="nav-item"><a class="nav-link" href="#nodes" data-page="nodes">节点</a></li>
          <li class="nav-item"><a class="nav-link" href="#sessions" data-page="sessions">会话</a></li>
          <li class="nav-item"><a class="nav-link" href="#policy" data-page="policy">白名单</a></li>
          <li class="nav-item"><a class="nav-link" href="#logs" data-page="logs">日志</a></li>
          <li class="nav-item"><a class="nav-link" href="#settings" data-page="settings">设置</a></li>
        </ul>
      </div>
    </div>

    <div class="page-body">
      <div class="container-xl">

        <div class="row row-deck row-cards" id="cards" data-page="dashboard"></div>

        <div data-page="dashboard">
        <div class="card mt-3" id="systemCard" style="display:none">
          <div class="card-header">
            <h3 class="card-title">系统</h3>
            <div class="card-actions text-secondary small" id="sysUptime"></div>
          </div>
          <div class="card-body">
            <div class="row g-3">
              <div class="col-md-3"><div class="text-secondary small">CPU</div><div class="metric" id="sysCpu">-</div></div>
              <div class="col-md-3"><div class="text-secondary small">内存</div><div class="metric" id="sysMem">-</div><div class="metric-sub" id="sysMemSub"></div></div>
              <div class="col-md-3"><div class="text-secondary small">下载</div><div class="metric" id="sysRx">-</div></div>
              <div class="col-md-3"><div class="text-secondary small">上传</div><div class="metric" id="sysTx">-</div></div>
            </div>
            <div class="row mt-3">
              <div class="col-md-6"><div id="sysCpuChart"></div></div>
              <div class="col-md-6"><div id="sysNetChart"></div></div>
            </div>
          </div>
        </div>

        </div>

        <div class="row row-deck row-cards mt-1" data-page="dashboard">
          <div class="col-lg-8">
            <div class="card">
              <div class="card-header">
                <h3 class="card-title">请求趋势</h3>
                <div class="card-actions">
                  <div class="btn-group btn-group-sm" id="rangeTabs" role="group">
                    <button class="btn btn-outline-secondary" data-range="30m">30 分</button>
                    <button class="btn btn-outline-secondary active" data-range="1h">1 时</button>
                    <button class="btn btn-outline-secondary" data-range="6h">6 时</button>
                    <button class="btn btn-outline-secondary" data-range="12h">12 时</button>
                    <button class="btn btn-outline-secondary" data-range="24h">24 时</button>
                    <button class="btn btn-outline-secondary" data-range="3d">3 天</button>
                    <button class="btn btn-outline-secondary" data-range="7d">7 天</button>
                  </div>
                </div>
              </div>
              <div class="card-body"><div id="chartReq"></div></div>
            </div>
          </div>
          <div class="col-lg-4">
            <div class="card">
              <div class="card-header"><h3 class="card-title">平均耗时</h3></div>
              <div class="card-body">
                <div id="chartLat"></div>
                <div class="text-secondary small mt-2" id="latSummary"></div>
              </div>
            </div>
          </div>
        </div>

        <div class="card mt-3" data-page="policy">
          <div class="card-header">
            <h3 class="card-title">白名单</h3>
            <div class="card-actions text-secondary small">启动参数为最低基线，后台添加的条目落盘并立即生效</div>
          </div>
          <div class="card-body">
            <div class="input-group mb-3">
              <input id="allowValue" class="form-control" placeholder="*.njust.edu.cn 或 202.119.0.0/16" autocomplete="off">
              <button class="btn btn-primary" onclick="addAllow()">添加</button>
            </div>
            <div class="text-secondary small mb-2" id="allowHint"></div>
            <div class="table-responsive">
              <table class="table table-vcenter table-tight">
                <thead><tr><th>条目</th><th>来源</th><th>添加时间</th><th class="w-1"></th></tr></thead>
                <tbody id="allowRows"><tr><td colspan="4" class="text-secondary">加载中</td></tr></tbody>
              </table>
            </div>
          </div>
        </div>

        <div class="card mt-3" data-page="nodes">
          <div class="card-header">
            <h3 class="card-title">出口节点</h3>
            <div class="card-actions text-secondary small">
              先登记节点，agent 才能上线
              <button class="btn btn-sm btn-outline-secondary ms-2" onclick="reloadNodes()">重新读取</button>
            </div>
          </div>
          <div class="card-body">
            <div class="row g-2 mb-3">
              <div class="col-md-4">
                <input id="nodeId" class="form-control" placeholder="节点 ID，例如 bj-1" autocomplete="off">
              </div>
              <div class="col-md-4">
                <input id="nodeName" class="form-control" placeholder="名称（可选）" autocomplete="off">
              </div>
              <div class="col-md-2">
                <button class="btn btn-primary w-100" onclick="createNode()">添加节点</button>
              </div>
            </div>
            <div class="text-secondary small mb-2" id="nodeHint"></div>
            <div class="alert alert-info token-box" id="nodeToken"></div>
            <div class="table-responsive">
              <table class="table table-vcenter table-tight">
                <thead><tr><th>节点</th><th>名称</th><th>状态</th><th>出口 IP</th><th>版本</th>
                  <th title="容量权重：越大分到的并发越多">权重</th>
                  <th title="并发上限：0 表示只受权重约束">上限</th>
                  <th>任务</th><th>异常</th><th>冻结</th><th>在途</th><th class="w-1"></th></tr></thead>
                <tbody id="nodes"><tr><td colspan="12" class="text-secondary">还没有添加节点</td></tr></tbody>
              </table>
            </div>
          </div>
        </div>

        <div class="card mt-3" data-page="sessions">
          <div class="card-header">
            <h3 class="card-title">会话</h3>
            <div class="card-actions">
              <button class="btn btn-sm btn-outline-secondary" onclick="purge(30)">清理空闲 30 分钟</button>
              <button class="btn btn-sm btn-outline-secondary" onclick="purge(120)">清理空闲 2 小时</button>
              <button class="btn btn-sm btn-outline-primary" onclick="load()">刷新</button>
            </div>
          </div>
          <div class="card-body">
            <div class="d-flex gap-2 mb-2">
              <input id="sessionFilter" class="form-control form-control-sm"
                     placeholder="按学号、IP、会话或 UA 过滤" oninput="sessionPage=0;renderSessions()">
              <div class="btn-group btn-group-sm flex-shrink-0" id="kindTabs">
                <button class="btn btn-outline-secondary active" data-kind="all">全部</button>
                <button class="btn btn-outline-secondary" data-kind="app">App</button>
                <button class="btn btn-outline-secondary" data-kind="web">浏览器</button>
              </div>
            </div>
            <div class="table-responsive">
              <table class="table table-vcenter table-tight">
                <thead><tr><th>学号 / 会话</th><th>来源 IP</th><th>UA</th><th>空闲</th><th>Cookie</th>
                  <th>登录态</th><th>凭据剩余</th><th>请求</th><th class="w-1"></th></tr></thead>
                <tbody id="rows"><tr><td colspan="9" class="text-secondary">加载中</td></tr></tbody>
              </table>
            </div>
            <div class="d-flex align-items-center justify-content-between mt-2" id="pager"></div>
          </div>
        </div>

        <div class="row mt-3" data-page="logs">
          <div class="col-lg-6">
            <div class="card h-100">
              <div class="card-header"><h3 class="card-title">上游目标</h3></div>
              <div class="card-body">
                <div class="table-responsive">
                  <table class="table table-vcenter table-tight">
                    <thead><tr><th>目标</th><th>请求</th><th>异常</th><th>需重登</th><th>最后状态</th><th>最后请求</th></tr></thead>
                    <tbody id="targets"><tr><td colspan="6" class="text-secondary">最近没有请求</td></tr></tbody>
                  </table>
                </div>
              </div>
            </div>
          </div>
          <div class="col-lg-6">
            <div class="card h-100">
              <div class="card-header"><h3 class="card-title">异常分类</h3></div>
              <div class="card-body">
                <div class="table-responsive">
                  <table class="table table-vcenter table-tight">
                    <thead><tr><th>类型</th><th class="text-end">次数</th></tr></thead>
                    <tbody id="outcomes"><tr><td colspan="2" class="text-secondary">暂无数据</td></tr></tbody>
                  </table>
                </div>
              </div>
            </div>
          </div>
        </div>

        <div class="card mt-3" data-page="logs">
          <div class="card-header">
            <h3 class="card-title">审计日志</h3>
            <div class="card-actions text-secondary small">登录、白名单与节点操作，保留最近 200 条</div>
          </div>
          <div class="card-body">
            <div class="table-responsive">
              <table class="table table-vcenter table-tight">
                <thead><tr><th>时间</th><th>操作</th><th>操作者</th><th>对象</th></tr></thead>
                <tbody id="audit"><tr><td colspan="4" class="text-secondary">暂无记录</td></tr></tbody>
              </table>
            </div>
          </div>
        </div>

        <div class="card mt-3" data-page="settings">
          <div class="card-header">
            <h3 class="card-title">版本与更新</h3>
            <div class="card-actions">
              <button class="btn btn-sm btn-outline-primary" onclick="checkUpdate()">检查更新</button>
            </div>
          </div>
          <div class="card-body">
            <div class="row g-3">
              <div class="col-md-4">
                <div class="text-secondary small">当前版本</div>
                <div class="metric" id="updateCurrent">-</div>
              </div>
              <div class="col-md-4">
                <div class="text-secondary small">最新版本</div>
                <div class="metric" id="updateLatest">-</div>
                <div class="metric-sub" id="updateLatestAt"></div>
              </div>
              <div class="col-md-4">
                <div class="text-secondary small">本机平台</div>
                <div class="mono mt-1" id="updatePlatform">-</div>
              </div>
            </div>
            <div class="text-secondary small mt-3" id="updateHint"></div>
            <details class="mt-2" id="updateNotesBox" style="display:none">
              <summary class="text-secondary small">更新说明</summary>
              <pre class="mono mt-2" id="updateNotes" style="white-space:pre-wrap;max-height:220px;overflow:auto"></pre>
            </details>
            <div class="btn-list mt-3">
              <button class="btn btn-sm btn-primary" id="updateAgentBtn" onclick="applyUpdate('agent')" disabled>
                更新 agent 包
              </button>
              <button class="btn btn-sm btn-outline-danger" id="updateControllerBtn" onclick="applyUpdate('controller')" disabled>
                更新 controller
              </button>
              <a class="btn btn-sm btn-outline-secondary" id="updateReleaseLink" target="_blank" rel="noopener" style="display:none">
                打开发布页
              </a>
            </div>
            <div class="form-text text-secondary mt-2">
              检查只读取 GitHub，不改任何状态。两个更新按钮都需要手动点击；
              agent 包写入后会等节点下次心跳，controller 会替换自身并重启。
            </div>
          </div>
        </div>

        <div class="card mt-3" data-page="settings">
          <div class="card-header">
            <h3 class="card-title">设置</h3>
            <div class="card-actions text-secondary small">
              保存后即时生效，不需要重启
              <button class="btn btn-sm btn-outline-secondary ms-2" onclick="reloadSettingsForm()">重新读取</button>
            </div>
          </div>
          <div class="card-body">
            <label class="form-label">对外地址（生成 agent 一键命令时使用）</label>
            <div class="input-group mb-2">
              <input id="settingPublicUrl" class="form-control" placeholder="https://proxy.example.com" autocomplete="off">
              <button class="btn btn-primary" onclick="saveSettings()">保存</button>
            </div>
            <div class="form-text text-secondary mb-3" id="settingHint"></div>

            <label class="form-label">更新下载前缀（可选）</label>
            <div class="input-group mb-2">
              <input id="settingDownloadPrefix" class="form-control" placeholder="https://gh-proxy.com" autocomplete="off">
              <button class="btn btn-outline-primary" onclick="saveDownloadPrefix()">保存</button>
            </div>
            <div class="form-text text-secondary mb-3" id="downloadPrefixHint">
              国内服务器访问 github.com 的 release 下载可能超时，填镜像前缀即可。
              检查更新仍走官方 API，只改写资产下载地址。留空表示直连。
            </div>

            <div class="form-check form-switch mb-1">
              <input class="form-check-input" type="checkbox" id="settingMultiExit" onchange="saveMultiExit()">
              <label class="form-check-label" for="settingMultiExit">多出口派发</label>
            </div>
            <div class="form-text text-secondary mb-3" id="multiExitHint">
              关闭时所有请求由本机直连。打开后按节点负载分派，保存立即生效，不需要重启。
            </div>

            <div class="form-check form-switch mb-1">
              <input class="form-check-input" type="checkbox" id="settingFailClosed" onchange="saveFailClosed()">
              <label class="form-check-label" for="settingFailClosed">无可用节点时拒绝请求</label>
            </div>
            <div class="form-text text-secondary mb-3">
              打开后，多出口开启但没有可用节点时直接返回 503，不退回本机出口。
              退回本机会把 controller 的公网 IP 暴露给上游，一旦被风控冻结，所有用户一起不可用。
            </div>

            <hr>
            <label class="form-label">限流与运行参数</label>
            <div class="row g-2">
              <div class="col-md-3">
                <label class="form-label small">会话限流（次/分）</label>
                <input id="setRateLimit" type="number" min="0" max="100000" class="form-control form-control-sm">
              </div>
              <div class="col-md-3">
                <label class="form-label small">全局并发</label>
                <input id="setMaxInFlight" type="number" min="0" max="4096" class="form-control form-control-sm">
              </div>
              <div class="col-md-3">
                <label class="form-label small">学号限流（次/秒）</label>
                <input id="setAccountRate" type="number" min="0" max="1000" class="form-control form-control-sm">
              </div>
              <div class="col-md-3">
                <label class="form-label small">学号突发</label>
                <input id="setAccountBurst" type="number" min="0" max="10000" class="form-control form-control-sm">
              </div>
              <div class="col-md-3">
                <label class="form-label small">节点限流（次/秒）</label>
                <input id="setNodeRate" type="number" min="0" max="1000" class="form-control form-control-sm">
              </div>
              <div class="col-md-3">
                <label class="form-label small">节点突发</label>
                <input id="setNodeBurst" type="number" min="0" max="10000" class="form-control form-control-sm">
              </div>
              <div class="col-md-3">
                <label class="form-label small">排队上限（毫秒）</label>
                <input id="setQueueWait" type="number" min="0" max="300000" class="form-control form-control-sm">
              </div>
              <div class="col-md-3 d-flex align-items-end">
                <button class="btn btn-primary btn-sm w-100" onclick="saveRuntime()">保存运行参数</button>
              </div>
            </div>
            <div class="form-text text-secondary mt-2">
              这里的输入不会被自动刷新改写；要放弃修改，点右上角「重新读取」。
            </div>
            <div class="form-check form-switch mt-2">
              <input class="form-check-input" type="checkbox" id="setTrustProxy" onchange="saveTrustProxy()">
              <label class="form-check-label small" for="setTrustProxy">信任反向代理的 X-Forwarded-For</label>
            </div>
            <div class="form-text text-secondary mb-3" id="runtimeHint">
              打开后来源 IP 取 X-Forwarded-For 第一段。只有代理只监听回环、外部无法直连时才安全，
              否则任何人都能伪造来源 IP。
            </div>

            <div class="row g-2 text-secondary small mb-3" id="settingReadOnly"></div>

            <hr>
            <label class="form-label">修改后台账号密码</label>
            <div class="row g-2">
              <div class="col-md-3"><input id="credCurrent" type="password" class="form-control" placeholder="当前密码" autocomplete="current-password"></div>
              <div class="col-md-3"><input id="credUser" class="form-control" placeholder="新账号（留空不改）" autocomplete="username"></div>
              <div class="col-md-3"><input id="credPassword" type="password" class="form-control" placeholder="新密码（至少 8 位）" autocomplete="new-password"></div>
              <div class="col-md-3"><button class="btn btn-outline-danger w-100" onclick="saveCredentials()">更新并重新登录</button></div>
            </div>
            <div class="form-text text-secondary" id="credHint"></div>
          </div>
        </div>

        <div class="card mt-3" data-page="logs">
          <div class="card-header">
            <h3 class="card-title">最近请求</h3>
            <div class="card-actions text-secondary small">最近 30 条，记录学号、目标、路径、出口与耗时</div>
          </div>
          <div class="card-body">
            <div class="table-responsive">
              <table class="table table-vcenter table-tight">
                <thead><tr><th>时间</th><th>学号</th><th>目标</th><th>路径</th><th>出口</th><th>状态</th><th>耗时</th><th>详情</th></tr></thead>
                <tbody id="recentRequests"><tr><td colspan="8" class="text-secondary">还没有请求</td></tr></tbody>
              </table>
            </div>
          </div>
        </div>

        <div class="card mt-3" data-page="logs">
          <div class="card-header">
            <h3 class="card-title">冻结记录</h3>
            <div class="card-actions text-secondary small">
              命中冻结页时保存原文，保留最近 100 条或 30 天
              <button class="btn btn-sm btn-outline-danger ms-2" onclick="clearFreezes()">清空</button>
            </div>
          </div>
          <div class="card-body">
            <div class="table-responsive">
              <table class="table table-vcenter table-tight">
                <thead><tr><th>时间</th><th>学号</th><th>目标</th><th>路径</th><th>节点</th><th>状态</th><th>大小</th><th></th></tr></thead>
                <tbody id="freezes"><tr><td colspan="8" class="text-secondary">还没有冻结记录</td></tr></tbody>
              </table>
            </div>
          </div>
        </div>

        <div class="card mt-3" data-page="logs">
          <div class="card-header">
            <h3 class="card-title">最近异常</h3>
            <div class="card-actions text-secondary small">只记目标、路径、状态与类型，不含参数和响应内容</div>
          </div>
          <div class="card-body">
            <div class="table-responsive">
              <table class="table table-vcenter table-tight">
                <thead><tr><th>时间</th><th>学号</th><th>目标</th><th>路径</th><th>出口</th><th>状态</th><th>耗时</th><th>类型</th><th>详情</th></tr></thead>
                <tbody id="events"><tr><td colspan="9" class="text-secondary">最近没有异常</td></tr></tbody>
              </table>
            </div>
          </div>
        </div>

      </div>
    </div>
  </div>
</div>
<script src="/__admin__/assets/tabler.min.js"></script>
<script>
const OUTCOME_LABELS = {
  ok: "成功", preflight: "CORS 预检", upstream_4xx: "上游 4xx", upstream_5xx: "上游 5xx",
  upstream_timeout: "上游超时", upstream_error: "代理错误", upstream_blocked: "需重登",
  session_required: "需重登", rate_limited: "限流", target_denied: "目标拒绝",
  login_ok: "登录成功", login_failed: "登录失败", logout: "退出登录",
  allowlist_add: "添加白名单", allowlist_remove: "删除白名单",
  node_create: "创建节点", node_rotate: "重置令牌", node_delete: "删除节点",
  node_enable: "启用节点", node_disable: "禁用节点", node_update: "修改节点",
  bad_envelope: "请求格式错误", too_large: "请求过大"
};

function esc(value) {
  return String(value == null ? "" : value).replace(/[&<>"']/g, function (ch) {
    return { "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[ch];
  });
}

function fmt(seconds) {
  seconds = Number(seconds || 0);
  if (seconds < 60) return seconds + " 秒";
  if (seconds < 3600) return Math.floor(seconds / 60) + " 分钟";
  if (seconds < 86400) return Math.floor(seconds / 3600) + " 小时";
  return Math.floor(seconds / 86400) + " 天";
}

// 图表数据按容器 id 存一份，悬停时按索引取数值。
const chartData = {};

const RANGE_LABELS = {
  "30m": "30 分钟", "1h": "1 小时", "6h": "6 小时",
  "12h": "12 小时", "24h": "24 小时", "3d": "3 天", "7d": "7 天"
};

function renderChart(id, series, points, height) {
  height = height || 120;
  points = points || [];
  const labels = points.map(function (p) { return typeof p === "string" ? p : (p.minute || ""); });
  const at = points.map(function (p) { return typeof p === "string" ? p : (p.at || p.minute || ""); });
  chartData[id] = { series: series, labels: labels, at: at };
  const width = 720;
  let max = 1;
  series.forEach(function (item) {
    item.values.forEach(function (value) { if (value > max) max = value; });
  });
  const count = labels.length;
  const step = count > 1 ? width / (count - 1) : width;

  let svg = '<svg viewBox="0 0 ' + width + " " + height +
    '" preserveAspectRatio="none" style="width:100%;height:' + height + 'px">';
  svg += '<line x1="0" y1="' + (height - 0.5) + '" x2="' + width + '" y2="' +
    (height - 0.5) + '" stroke="#e6e8eb" stroke-width="1"></line>';
  series.forEach(function (item) {
    const points = item.values.map(function (value, index) {
      const x = (index * step).toFixed(1);
      const y = (height - (value / max) * (height - 8)).toFixed(1);
      return x + "," + y;
    }).join(" ");
    svg += '<polyline fill="none" stroke="' + item.color +
      '" stroke-width="1.5" stroke-linejoin="round" points="' + points + '"></polyline>';
  });
  svg += '<line class="hover-line" x1="0" y1="0" x2="0" y2="' + height +
    '" stroke="#adb5bd" stroke-width="1" stroke-dasharray="3 3" style="opacity:0"></line>';
  svg += "</svg>";

  return '<div class="chart-wrap" data-chart="' + id + '">' + svg +
    '<div class="chart-tip"></div></div>';
}

// 悬停：换算到最近的点，显示竖线、数值和完整时刻。
// 用事件委托，图表每次刷新重绘也不需要重新绑定。
function bindChartHover() {
  document.addEventListener("mousemove", function (event) {
    const wrap = event.target.closest ? event.target.closest(".chart-wrap") : null;
    if (!wrap) return;
    const data = chartData[wrap.getAttribute("data-chart")];
    const svg = wrap.querySelector("svg");
    const tip = wrap.querySelector(".chart-tip");
    const line = wrap.querySelector(".hover-line");
    if (!data || !svg || !tip || !line) return;

    const rect = svg.getBoundingClientRect();
    if (event.clientX < rect.left || event.clientX > rect.right) return;

    const count = data.labels.length;
    const ratio = (event.clientX - rect.left) / rect.width;
    const index = Math.min(count - 1, Math.max(0, Math.round(ratio * (count - 1))));

    const x = (count > 1 ? index / (count - 1) : 0) * 720;
    line.setAttribute("x1", x);
    line.setAttribute("x2", x);
    line.style.opacity = "1";

    const rows = data.series.map(function (item) {
      const value = item.values[index] || 0;
      return '<div><span class="swatch" style="background:' + item.color + '"></span>' +
        item.name + " " + value + (item.suffix || "") + "</div>";
    }).join("");
    tip.innerHTML = '<div class="chart-tip-time">' +
      esc((data.at && data.at[index]) || data.labels[index] || "") + "</div>" + rows;
    tip.style.display = "block";

    const wrapRect = wrap.getBoundingClientRect();
    let left = event.clientX - wrapRect.left + 14;
    if (left + tip.offsetWidth > wrapRect.width) {
      left = event.clientX - wrapRect.left - tip.offsetWidth - 14;
    }
    tip.style.left = Math.max(2, left) + "px";
    tip.style.top = Math.max(2, event.clientY - wrapRect.top - tip.offsetHeight - 10) + "px";
  });

  document.addEventListener("mouseout", function (event) {
    const wrap = event.target.closest ? event.target.closest(".chart-wrap") : null;
    if (!wrap) return;
    if (event.relatedTarget && wrap.contains(event.relatedTarget)) return;
    const tip = wrap.querySelector(".chart-tip");
    const line = wrap.querySelector(".hover-line");
    if (tip) tip.style.display = "none";
    if (line) line.style.opacity = "0";
  });
}

function card(label, value, warn, sub) {
  return '<div class="col-sm-6 col-lg-3"><div class="card"><div class="card-body">' +
    '<div class="text-secondary small">' + esc(label) + "</div>" +
    '<div class="metric' + (warn ? " warn" : "") + '">' + esc(value) + "</div>" +
    (sub ? '<div class="metric-sub">' + esc(sub) + "</div>" : "") +
    "</div></div></div>";
}

let metricsRange = "1h";
let sessionRows = [];
let sessionPage = 0;
const SESSION_PAGE_SIZE = 20;

// 数据没变就不重写 DOM。轮询只负责把新值送进来，不制造无意义的回流和闪烁。
const renderCache = {};

function renderIfChanged(key, signature) {
  const next = JSON.stringify(signature);
  if (renderCache[key] === next) return false;
  renderCache[key] = next;
  return true;
}

let loadInFlight = false;

async function load() {
  // 标签页在后台时不拉数据：没人在看，省请求也省电量。
  if (document.visibilityState === "hidden") return;
  // 上一轮还没回来就跳过，避免网络慢时请求越堆越多。
  if (loadInFlight) return;
  loadInFlight = true;
  try {
    await loadInner();
  } catch (error) {
    document.getElementById("updated").textContent = "刷新失败：" + (error && error.message ? error.message : error);
  } finally {
    loadInFlight = false;
  }
}

async function loadInner() {
  const [status, data, metrics, nodes, allowlist, freezes, requests, settings, system, update] = await Promise.all([
    fetch("/__admin__/api/status").then(function (r) { return r.json(); }),
    fetch("/__admin__/api/sessions").then(function (r) { return r.json(); }),
    fetch("/__admin__/api/metrics?range=" + encodeURIComponent(metricsRange))
      .then(function (r) { return r.json(); }),
    fetch("/__admin__/api/nodes").then(function (r) { return r.json(); }),
    fetch("/__admin__/api/allowlist").then(function (r) { return r.json(); }),
    fetch("/__admin__/api/freezes").then(function (r) { return r.json(); }),
    fetch("/__admin__/api/requests?limit=30").then(function (r) { return r.json(); }),
    fetch("/__admin__/api/settings").then(function (r) { return r.json(); }),
    fetch("/__admin__/api/system").then(function (r) { return r.json(); }),
    fetch("/__admin__/api/update").then(function (r) { return r.json(); })
  ]);

  const store = status.store || {};
  const latency = metrics.latency || {};
  const total = metrics.totalRequests || 0;
  const errorRate = total > 0 ? ((metrics.totalErrors || 0) * 100 / total) : 0;

  document.getElementById("versionBadge").textContent = status.version || "-";

  // 冻结页命中说明出口 IP 已经被上游风控，必须显眼提示，不能埋在日志里。
  const bannerWrap = document.getElementById("freezeBannerWrap");
  if ((status.freezeRecent || 0) > 0) {
    const node = status.freezeLastNode ? esc(status.freezeLastNode) : "本机";
    document.getElementById("freezeBanner").innerHTML =
      "最近一小时命中冻结页 " + status.freezeRecent + " 次，最后一次 " +
      esc(status.freezeLast || "") + "，出口 " + node + "。请检查该出口是否已被上游封禁。";
    bannerWrap.style.display = "";
  } else {
    bannerWrap.style.display = "none";
  }
  document.getElementById("cards").innerHTML =
    card("内存会话", (status.sessions || 0) + " / " + (status.maxSessions || "-")) +
    card("凭据库条目", (store.entries || 0) + " / " + (store.maxEntries || "-")) +
    card("即将过期", (store.expiringSoon || 0) + " 条", (store.expiringSoon || 0) > 0) +
    card("近 " + (RANGE_LABELS[metricsRange] || "1 小时") + "请求", total) +
    card("错误率", errorRate.toFixed(1) + "%", errorRate >= 20) +
    card("p95 耗时", (latency.p95 || 0) + " ms") +
    card("会话状态", metrics.suspected ? "多次需重登" : "正常", metrics.suspected) +
    card("加密", store.encrypted ? "AES-GCM" : "明文", !store.encrypted);

  const series = metrics.series || [];
  if (renderIfChanged("charts", [metricsRange, series])) {
    document.getElementById("chartReq").innerHTML = renderChart("chartReq", [
      { name: "请求", values: series.map(function (p) { return p.requests; }), color: "#206bc4" },
      { name: "异常", values: series.map(function (p) { return p.errors; }), color: "#d63939" }
    ], series, 130);
    document.getElementById("chartLat").innerHTML = renderChart("chartLat", [
      { name: "平均", values: series.map(function (p) { return p.avgMs; }), color: "#2fb344", suffix: " ms" }
    ], series, 130);
  }
  document.getElementById("latSummary").textContent =
    "p50 " + (latency.p50 || 0) + " ms · p95 " + (latency.p95 || 0) +
    " ms · 最大 " + (latency.max || 0) + " ms · 样本 " + (latency.count || 0) +
    (metrics.flagged ? " · 累计需重登 " + metrics.flagged + " 次" : "");

  renderAllowlist(allowlist);
  renderAudit(allowlist.audit || []);
  renderRecentRequests(requests.requests || []);
  renderFreezes(freezes.items || []);
  renderSettings(settings);
  renderSystem(system);
  renderUpdate(update);
  renderNodes(nodes.nodes || [], status.version);
  renderTargets(metrics);
  renderOutcomes(metrics);
  renderEvents(metrics);

  sessionRows = data.sessions || [];
  renderSessions();
  document.getElementById("updated").textContent =
    "更新于 " + new Date().toLocaleTimeString() + " · 运行 " + status.uptime;
}

// 收起的会话记录在 Set 里，刷新重绘后保持原状。
const collapsedSessions = new Set();
let sessionKind = "all";

function matchSessionKind(ua) {
  const isApp = /LiKeCheng\//i.test(ua || "");
  if (sessionKind === "app") return isApp;
  if (sessionKind === "web") return !isApp;
  return true;
}

function toggleUA(id) {
  if (collapsedSessions.has(id)) {
    collapsedSessions.delete(id);
  } else {
    collapsedSessions.add(id);
  }
  renderSessions();
}

function renderSessions() {
  const tbody = document.getElementById("rows");
  const pager = document.getElementById("pager");
  const keyword = (document.getElementById("sessionFilter").value || "").trim().toLowerCase();
  const visible = sessionRows.filter(function (r) {
    if (!matchSessionKind(r.userAgent)) return false;
    if (!keyword) return true;
    return [r.account, r.remoteIp, r.id, r.userAgent]
      .some(function (field) { return String(field || "").toLowerCase().indexOf(keyword) >= 0; });
  });
  const total = visible.length;
  const pages = Math.max(1, Math.ceil(total / SESSION_PAGE_SIZE));
  if (sessionPage > pages - 1) sessionPage = pages - 1;
  if (sessionPage < 0) sessionPage = 0;

  // 会话列表没变化就不重建，避免每 5 秒把选中的文字和按钮焦点清掉。
  // 展开状态也在签名里，否则点击展开会被判成“没变化”而不重绘。
  if (!renderIfChanged("sessions", [sessionPage, sessionKind, keyword, visible, Array.from(collapsedSessions)])) return;

  if (!total) {
    tbody.innerHTML = '<tr><td colspan="9" class="text-secondary">当前没有活跃会话</td></tr>';
    pager.innerHTML = "";
    return;
  }

  const start = sessionPage * SESSION_PAGE_SIZE;
  tbody.innerHTML = visible.slice(start, start + SESSION_PAGE_SIZE).map(function (r) {
    const account = r.account
      ? '<span class="badge bg-blue-lt">' + esc(r.account) + "</span>"
      : '<span class="text-secondary">未记录</span>';
    const login = r.hasLogin
      ? '<span class="badge bg-green-lt">已登录</span>'
      : '<span class="text-secondary">无</span>';
    const action = r.dormant ? "清除" : "踢出";
    return "<tr><td>" + account + ' <span class="mono text-secondary">' + esc(r.id) + "</span></td>" +
      "<td>" + esc(r.remoteIp || "—") + "</td>" +
      '<td class="ua-cell"><span class="ua-text' + (collapsedSessions.has(r.id) ? " collapsed" : "") + '" title="' + esc(r.userAgent || "") +
      '" onclick="toggleUA(\'' + r.id + '\')">' + esc(r.userAgent || "—") + "</span></td>" +
      "<td>" + fmt(r.idleSeconds) + "</td><td>" + r.cookies + "</td><td>" + login +
      "</td><td>" + esc(r.expiresIn || "会话级") + "</td><td>" + r.requests + "</td>" +
      '<td><button class="btn btn-sm btn-outline-danger" onclick="kick(\'' + esc(r.id) + "')\">" + action + "</button></td></tr>";
  }).join("");

  pager.innerHTML = '<span class="text-secondary small">第 ' + (sessionPage + 1) + " / " + pages +
    " 页 · 共 " + total + " 条</span>" +
    '<span><button class="btn btn-sm btn-outline-secondary me-1" onclick="sessionPage--;renderSessions()"' +
    (sessionPage === 0 ? " disabled" : "") + ">上一页</button>" +
    '<button class="btn btn-sm btn-outline-secondary" onclick="sessionPage++;renderSessions()"' +
    (sessionPage >= pages - 1 ? " disabled" : "") + ">下一页</button></span>";
}

function fmtRate(kb) {
  kb = Number(kb || 0);
  if (kb >= 1024) return (kb / 1024).toFixed(1) + " MB/s";
  return kb.toFixed(1) + " KB/s";
}

function renderSystem(data) {
  const card = document.getElementById("systemCard");
  if (!data || !data.supported) { card.style.display = "none"; return; }
  card.style.display = "block";
  document.getElementById("sysUptime").textContent = "运行 " + (data.uptime || "-");
  document.getElementById("sysCpu").textContent = Number(data.cpu || 0).toFixed(1) + "%";
  document.getElementById("sysMem").textContent = Number(data.mem || 0).toFixed(1) + "%";
  document.getElementById("sysMemSub").textContent =
    (data.memUsed || 0) + " / " + (data.memTotal || 0) + " MB";
  document.getElementById("sysRx").textContent = fmtRate(data.rxKBs);
  document.getElementById("sysTx").textContent = fmtRate(data.txKBs);

  const history = data.history || [];
  const sysLabels = history.map(function (p) { return p.at || ""; });
  document.getElementById("sysCpuChart").innerHTML =
    renderChart("sysCpuChart", [
      { name: "CPU", values: history.map(function (p) { return p.cpu; }), color: "#f59f00", suffix: " %" }
    ], sysLabels, 90) +
    '<div class="text-secondary small mt-1">CPU 使用率（最近 4 分钟）</div>';
  document.getElementById("sysNetChart").innerHTML =
    renderChart("sysNetChart", [
      { name: "下载", values: history.map(function (p) { return p.rxKBs; }), color: "#206bc4", suffix: " KB/s" },
      { name: "上传", values: history.map(function (p) { return p.txKBs; }), color: "#2fb344", suffix: " KB/s" }
    ], sysLabels, 90) + '<div class="text-secondary small mt-1">网络收发（最近 4 分钟）</div>';
}

let lastUpdateInfo = {};
// 更新进行中：后台每 5 秒刷新一次，不能让它把进度提示覆盖掉。
let updateInProgress = false;

function renderUpdate(data) {
  data = data || {};
  lastUpdateInfo = data;
  document.getElementById("updateCurrent").textContent = data.current || "-";
  document.getElementById("updateLatest").textContent =
    data.latest || (data.checked === false ? "尚未检查" : "-");
  document.getElementById("updatePlatform").textContent = data.platform || "-";
  document.getElementById("updateLatestAt").textContent =
    data.publishedAt ? "发布于 " + String(data.publishedAt).slice(0, 10) : "";
  document.getElementById("updateNotesBox").style.display = data.notes ? "" : "none";
  document.getElementById("updateNotes").textContent = data.notes || "";

  const link = document.getElementById("updateReleaseLink");
  link.style.display = data.url ? "" : "none";
  link.href = data.url || "#";

  const agentBtn = document.getElementById("updateAgentBtn");
  const controllerBtn = document.getElementById("updateControllerBtn");
  // 没有清单说明产物没签名，装了也验不过，直接禁止点击。
  const installable = data.hasUpdate && data.manifest;
  agentBtn.disabled = updateInProgress || !installable;
  controllerBtn.disabled = updateInProgress || !installable;

  let hint = "";
  if (updateInProgress) {
    // 正在下载或校验，保留进度文本，不要改。
    hint = null;
  } else if (data.error) {
    hint = data.error;
  } else if (data.hasUpdate) {
    hint = "有新版本 " + data.latest + "，可以更新 agent 包或 controller。";
  } else if (data.latest) {
    hint = "已是最新版本。";
  } else {
    hint = "尚未检查，点击右上角「检查更新」。";
  }
  if (hint !== null) {
    document.getElementById("updateHint").textContent = hint;
  }
}

async function checkUpdate() {
  const hint = document.getElementById("updateHint");
  hint.textContent = "正在检查…";
  const response = await fetch("/__admin__/api/update/check", { method: "POST" });
  const result = await response.json();
  if (!response.ok) {
    hint.textContent = result.error || "检查失败";
    return;
  }
  renderUpdate(result);
}

async function applyUpdate(target) {
  const info = lastUpdateInfo || {};
  const label = target === "agent" ? "agent 包" : "controller 自身";
  if (!confirm("确认更新 " + label + " 到 " + (info.latest || "") + "？\n\n" +
      (target === "controller" ? "controller 会替换二进制并重启，期间短暂不可用。" : "节点会在下次心跳时升级。"))) {
    return;
  }

  const hint = document.getElementById("updateHint");
  const started = Date.now();
  updateInProgress = true;
  document.getElementById("updateAgentBtn").disabled = true;
  document.getElementById("updateControllerBtn").disabled = true;
  hint.textContent = "正在下载并校验…（超过 3 分钟视为超时）";

  const abort = new AbortController();
  const timer = setTimeout(function () { abort.abort(); }, 180000);
  try {
    const response = await fetch("/__admin__/api/update/apply", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ target: target, expected: info.latest || "" }),
      signal: abort.signal
    });
    const result = await response.json();
    if (!response.ok) {
      hint.textContent = result.error || "更新失败";
      // 常见原因是服务器连不上 github.com，把判断直接写出来。
      if ((result.error || "").match(/timeout|handshake|deadline|connection/i)) {
        hint.textContent += "。服务器可能无法访问 GitHub，在下面填写「更新下载前缀」后重试。";
      }
      return;
    }
    hint.textContent = result.message || "已更新";
    if (target === "controller") {
      hint.textContent += "，页面稍后会自动断开。";
    }
  } catch (error) {
    if (error && error.name === "AbortError") {
      hint.textContent = "更新超时（3 分钟）。检查服务器能否访问 GitHub，或填写下载前缀。";
    } else {
      hint.textContent = "更新失败：" + (error && error.message ? error.message : error);
    }
  } finally {
    clearTimeout(timer);
    updateInProgress = false;
    const elapsed = Math.round((Date.now() - started) / 1000);
    if (elapsed >= 1 && hint.textContent.indexOf("已更新") < 0 && hint.textContent.indexOf("失败") < 0) {
      hint.textContent += "（耗时 " + elapsed + " 秒）";
    }
    load();
  }
}

// 表单只在打开页面时填一次，保存成功后按服务端返回值回填。
// 定时轮询只更新只读区域，绝不改写输入框，所以正在输入的内容不会被覆盖。
let settingsFormReady = false;

function renderSettings(data) {
  data = data || {};
  if (!settingsFormReady) {
    fillSettingsForm(data);
    settingsFormReady = true;
  }
  const ro = data.readOnly || {};
  document.getElementById("settingReadOnly").innerHTML =
    '<div class="col-md-3">会话 TTL：' + esc(ro.sessionTtl || "-") + "</div>" +
    '<div class="col-md-3">凭据 TTL：' + esc(ro.credentialTtl || "-") + "</div>" +
    '<div class="col-md-3">学号限速：' + esc(ro.accountRate || 0) + " 次/秒</div>" +
    '<div class="col-md-3">节点限速：' + esc(ro.nodeRate || 0) + " 次/秒</div>" +
    '<div class="col-md-3">排队上限：' + esc(ro.queueMaxWait || "-") + "</div>" +
    '<div class="col-md-9">配置库：<span class="mono">' + esc(ro.configPath || "-") + "</span></div>";
}

function fillSettingsForm(data) {
  document.getElementById("settingPublicUrl").value = data.publicUrl || "";
  document.getElementById("settingMultiExit").checked = !!data.multiExit;
  document.getElementById("settingFailClosed").checked = data.failClosed !== false;
  applyRuntimeValues(data);
  document.getElementById("settingDownloadPrefix").value = data.updateDownloadPrefix || "";
}

// applyRuntimeValues 只回填限流与运行参数，供首次加载和保存成功后共用。
function applyRuntimeValues(data) {
  document.getElementById("setRateLimit").value = data.rateLimit || 0;
  document.getElementById("setMaxInFlight").value = data.maxInFlight || 0;
  document.getElementById("setAccountRate").value = data.accountRate || 0;
  document.getElementById("setAccountBurst").value = data.accountBurst || 0;
  document.getElementById("setNodeRate").value = data.nodeRate || 0;
  document.getElementById("setNodeBurst").value = data.nodeBurst || 0;
  document.getElementById("setQueueWait").value = data.queueMaxWaitMs || 0;
  document.getElementById("setTrustProxy").checked = !!data.trustProxyHeaders;
}

// reloadSettingsForm 重新读一次服务端值并回填，用于放弃未保存的修改，
// 或者别的管理员改过配置后同步本页。
async function reloadSettingsForm() {
  const response = await fetch("/__admin__/api/settings");
  const data = await response.json();
  fillSettingsForm(data);
  document.getElementById("settingHint").textContent = "已重新读取当前生效值。";
}

async function saveCredentials() {
  const hint = document.getElementById("credHint");
  const payload = {
    currentPassword: document.getElementById("credCurrent").value || "",
    username: document.getElementById("credUser").value || "",
    password: document.getElementById("credPassword").value || ""
  };
  const response = await fetch("/__admin__/api/credentials", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(payload)
  });
  const result = await response.json();
  if (!response.ok) { hint.textContent = result.error || "更新失败"; return; }
  hint.textContent = result.message || "已更新，请重新登录";
  setTimeout(function () { location.href = "/__admin__/login"; }, 1200);
}

async function saveDownloadPrefix() {
  const hint = document.getElementById("downloadPrefixHint");
  const value = (document.getElementById("settingDownloadPrefix").value || "").trim();
  const response = await fetch("/__admin__/api/settings", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ updateDownloadPrefix: value })
  });
  const result = await response.json();
  if (!response.ok) {
    hint.textContent = result.error || "保存失败";
    return;
  }
  hint.textContent = value ? "已保存，下次更新将通过该镜像下载。" : "已保存，将直连 GitHub。";
  document.getElementById("settingDownloadPrefix").value = result.updateDownloadPrefix || "";
}

async function saveRuntime() {
  const hint = document.getElementById("runtimeHint");
  const payload = {
    rateLimit: Number(document.getElementById("setRateLimit").value || 0),
    maxInFlight: Number(document.getElementById("setMaxInFlight").value || 0),
    accountRate: Number(document.getElementById("setAccountRate").value || 0),
    accountBurst: Number(document.getElementById("setAccountBurst").value || 0),
    nodeRate: Number(document.getElementById("setNodeRate").value || 0),
    nodeBurst: Number(document.getElementById("setNodeBurst").value || 0),
    queueMaxWaitMs: Number(document.getElementById("setQueueWait").value || 0),
    trustProxyHeaders: document.getElementById("setTrustProxy").checked
  };
  const response = await fetch("/__admin__/api/settings", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify(payload)
  });
  const result = await response.json();
  if (!response.ok) {
    hint.textContent = result.error || "保存失败";
    return;
  }
  hint.textContent = "已保存，下一请求即生效。";
  applyRuntimeValues(result);
}

async function saveTrustProxy() {
  const toggle = document.getElementById("setTrustProxy");
  const hint = document.getElementById("runtimeHint");
  if (toggle.checked && !confirm("打开后来源 IP 取自请求头，只有代理仅监听回环时才安全。确认打开？")) {
    toggle.checked = false;
    return;
  }
  const response = await fetch("/__admin__/api/settings", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ trustProxyHeaders: toggle.checked })
  });
  const result = await response.json();
  if (!response.ok) {
    hint.textContent = result.error || "保存失败";
    toggle.checked = !toggle.checked;
    return;
  }
  hint.textContent = toggle.checked ? "已开始信任反向代理头。" : "已停止信任反向代理头。";
}

async function saveFailClosed() {
  const toggle = document.getElementById("settingFailClosed");
  const response = await fetch("/__admin__/api/settings", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ failClosed: toggle.checked })
  });
  const result = await response.json();
  if (!response.ok) {
    toggle.checked = !toggle.checked;
    document.getElementById("multiExitHint").textContent = result.error || "保存失败";
    return;
  }
  document.getElementById("multiExitHint").textContent = toggle.checked
    ? "已开启：没有可用节点时直接拒绝，不退回本机出口。"
    : "已关闭：没有可用节点时会退回本机出口。";
}

async function saveMultiExit() {
  const toggle = document.getElementById("settingMultiExit");
  const hint = document.getElementById("multiExitHint");
  const response = await fetch("/__admin__/api/settings", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ multiExit: toggle.checked })
  });
  const result = await response.json();
  if (!response.ok) {
    hint.textContent = result.error || "保存失败";
    toggle.checked = !toggle.checked;
    return;
  }
  hint.textContent = toggle.checked
    ? "已开启，请求将按节点负载分派。"
    : "已关闭，请求全部由本机直连。";
  load();
}

async function saveSettings() {
  const hint = document.getElementById("settingHint");
  const value = (document.getElementById("settingPublicUrl").value || "").trim();
  const response = await fetch("/__admin__/api/settings", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ publicUrl: value })
  });
  const result = await response.json();
  if (!response.ok) { hint.textContent = result.error || "保存失败"; return; }
  hint.textContent = "已保存";
  document.getElementById("settingPublicUrl").value = result.publicUrl || "";
}

// errorCell 把失败原因压成一行，鼠标悬停看全文。
function errorCell(text) {
  if (!text) return '<span class="text-secondary">—</span>';
  const short = text.length > 60 ? text.slice(0, 60) + "…" : text;
  return '<span class="small" title="' + esc(text) + '">' + esc(short) + "</span>";
}

function renderRecentRequests(items) {
  if (!renderIfChanged("recentRequests", items)) return;
  document.getElementById("recentRequests").innerHTML = items.length
    ? items.map(function (item) {
        const node = item.node ? esc(item.node) : '<span class="text-secondary">本机</span>';
        return "<tr><td class=\"text-secondary\">" + esc(item.at) + "</td><td>" +
          esc(item.account || "—") + '</td><td class="mono">' + esc(item.host) + "</td><td>" +
          esc(item.path || "/") + "</td><td>" + node + "</td><td>" + (item.status || "—") +
          "</td><td>" + (item.millis || 0) + " ms</td><td>" + errorCell(item.error) + "</td></tr>";
      }).join("")
    : '<tr><td colspan="8" class="text-secondary">还没有请求</td></tr>';
}

async function clearFreezes() {
  if (!confirm("确认清空全部冻结记录？原文会一并删除，无法恢复。")) return;
  const response = await fetch("/__admin__/api/freezes", { method: "POST" });
  const result = await response.json();
  if (!response.ok) { alert(result.error || "清空失败"); return; }
  load();
}

function renderFreezes(items) {
  if (!renderIfChanged("freezes", items)) return;
  document.getElementById("freezes").innerHTML = items.length
    ? items.map(function (item) {
        return "<tr><td class=\"text-secondary\">" + esc(item.at) + "</td><td>" +
          esc(item.account || "—") + "</td><td>" + esc(item.host) + '</td><td class="mono">' +
          esc(item.path) + "</td><td>" + esc(item.nodeId || "本机") + "</td><td>" +
          (item.status || "—") + "</td><td>" + Math.round((item.size || 0) / 1024) + " KB</td><td>" +
          '<a class="btn btn-sm btn-outline-secondary" target="_blank" rel="noopener" href="/__admin__/api/freezes/body?id=' +
          encodeURIComponent(item.id) + '">查看原文</a></td></tr>';
      }).join("")
    : '<tr><td colspan="8" class="text-secondary">还没有冻结记录</td></tr>';
}

function renderAudit(entries) {
  if (!renderIfChanged("audit", entries)) return;
  document.getElementById("audit").innerHTML = entries.length
    ? entries.slice(0, 50).map(function (entry) {
        return "<tr><td class=\"text-secondary\">" + esc(entry.at) + "</td><td>" +
          esc(OUTCOME_LABELS[entry.action] || entry.action) + "</td><td>" +
          esc(entry.user || "—") + '</td><td class="mono">' + esc(entry.detail || "—") + "</td></tr>";
      }).join("")
    : '<tr><td colspan="4" class="text-secondary">暂无记录</td></tr>';
}

function renderAllowlist(data) {
  if (!renderIfChanged("allowlist", data)) return;
  const rows = [];
  (data.base || []).forEach(function (value) {
    rows.push({ value: value, source: "启动参数", at: "", removable: false });
  });
  (data.extra || []).forEach(function (entry) {
    rows.push({ value: entry.value, source: "后台添加", at: entry.addedAt, removable: true });
  });
  document.getElementById("allowRows").innerHTML = rows.length
    ? rows.map(function (row) {
        return "<tr><td class=\"mono\">" + esc(row.value) + "</td><td>" + esc(row.source) +
          '</td><td class="text-secondary">' + esc(row.at || "—") + "</td><td>" +
          (row.removable
            ? '<button class="btn btn-sm btn-outline-danger" onclick="removeAllow(\'' +
              esc(row.value).replace(/'/g, "&#39;") + "')\">删除</button>"
            : '<span class="text-secondary small">固定</span>') + "</td></tr>";
      }).join("")
    : '<tr><td colspan="4" class="text-secondary">没有白名单条目</td></tr>';
}

// sizePair 把「已用/总量」按总量选单位：不到 1G 用 MB，超过用 GB。
// 小内存设备直接按 GB 取整会显示成 0G。
function sizePair(usedMB, totalMB) {
  const useGB = totalMB >= 1024;
  const div = useGB ? 1024 : 1;
  const unit = useGB ? "G" : "M";
  const used = useGB ? (usedMB / div).toFixed(1) : Math.round(usedMB);
  const total = useGB ? (totalMB / div).toFixed(1) : Math.round(totalMB);
  return used + unit + "/" + total + unit;
}

function hostCell(n) {
  const host = n.host || {};
  // 前面有反代而没开信任头时，controller 看到的来源是 127.0.0.1，
  // 这时用 agent 自报的地址，至少能看出节点在哪台机器上。
  let ip = n.publicIp || "";
  if (!ip || ip === "127.0.0.1" || ip === "::1") {
    ip = (host.ipv4 && host.ipv4[0]) || ip;
  }
  const lines = ['<div class="mono">' + esc(ip || "—") + "</div>"];

  const first = [];
  if (host.hostname) first.push(esc(host.hostname));
  if (host.load1) first.push("负载: " + Number(host.load1).toFixed(2));
  if (host.cpuPercent) first.push("CPU: " + Math.round(host.cpuPercent) + "%");
  if (first.length) lines.push('<div class="text-secondary small">' + first.join("　") + "</div>");

  const second = [];
  if (host.memTotalMb) {
    // 旧版 agent 只报占用百分比，没有已用量，按比例折算。
    const used = host.memUsedMb || Math.round(host.memTotalMb * (host.memPercent || 0) / 100);
    second.push("内存: " + sizePair(used, host.memTotalMb));
  } else if (host.memPercent) {
    second.push("内存: " + Math.round(host.memPercent) + "%");
  }
  if (host.diskTotalMb) {
    const used = host.diskUsedMb || Math.round(host.diskTotalMb * (host.diskPercent || 0) / 100);
    second.push("磁盘: " + sizePair(used, host.diskTotalMb));
  } else if (host.diskPercent) {
    second.push("磁盘: " + Math.round(host.diskPercent) + "%");
  }
  if (second.length) lines.push('<div class="text-secondary small">' + second.join("　") + "</div>");

  if (host.tailscale) {
    lines.push('<div class="text-secondary small">ts ' + esc(host.tailscale) + "</div>");
  }
  const all = [].concat(host.ipv4 || [], host.ipv6 || []).join(" ");
  const title = [host.os ? host.os + "/" + (host.arch || "") : "", all].filter(Boolean).join(" ");
  return '<div title="' + esc(title) + '">' + lines.join("") + "</div>";
}

// 节点表只在节点增减时重建；其余时间按单元格更新数值。
// 整表重建会换掉输入框，正在输入的权重和光标都会丢，所以结构没变就不重建。
let nodeRowKey = "";

function renderNodes(rows, controllerVersion) {
  const key = rows.map(function (n) { return n.id; }).join("\u0001");
  if (key !== nodeRowKey) {
    nodeRowKey = key;
    buildNodeRows(rows, controllerVersion);
    return;
  }
  rows.forEach(function (n) { patchNodeRow(n, controllerVersion); });
}

function nodeStateHTML(n) {
  if (!n.enabled) return '<span class="badge bg-red-lt">已禁用</span>';
  if (!n.online) return '<span class="badge bg-yellow-lt">未上线</span>';
  // 心跳在但隧道没建立：请求会退回 controller 直连，必须显式标出来。
  if (!n.tunnel) {
    return '<span class="badge bg-red-lt" title="agent 心跳正常，但数据面隧道未建立，请求会从 controller 直连发出">隧道断开</span>';
  }
  if (n.state === "draining") return '<span class="badge bg-yellow-lt">降级 ' + esc(n.drainUntil || "") + "</span>";
  return '<span class="badge bg-green-lt">正常</span>';
}

function nodeVersionHTML(n, controllerVersion) {
  return n.version && n.version !== controllerVersion
    ? '<span class="badge bg-red-lt" title="与 controller 版本不一致">' + esc(n.version) + "</span>"
    : esc(n.version || "—");
}

function nodeActionsHTML(n) {
  const toggle = n.enabled
    ? '<button class="btn btn-sm btn-outline-warning" onclick="nodeAction(\'disable\',\'' + esc(n.id) + "')\">禁用</button>"
    : '<button class="btn btn-sm btn-outline-success" onclick="nodeAction(\'enable\',\'' + esc(n.id) + "')\">启用</button>";
  return toggle +
    ' <button class="btn btn-sm btn-outline-primary" onclick="saveNodeLimits(\'' + esc(n.id) + "')\">保存参数</button>" +
    ' <button class="btn btn-sm btn-outline-secondary" onclick="nodeAction(\'rotate\',\'' +
    esc(n.id) + "')\">重置令牌</button>" +
    ' <button class="btn btn-sm btn-outline-danger" onclick="nodeAction(\'delete\',\'' +
    esc(n.id) + "')\">删除</button>";
}

function buildNodeRows(rows, controllerVersion) {
  const tbody = document.getElementById("nodes");
  if (!rows.length) {
    tbody.innerHTML = '<tr><td colspan="12" class="text-secondary">还没有添加节点</td></tr>';
    return;
  }
  tbody.innerHTML = rows.map(function (n) {
    const id = esc(n.id);
    return '<tr id="nd-' + id + '">' +
      '<td class="mono">' + id + "</td>" +
      '<td><input class="form-control form-control-sm node-name" id="n-' + id + '" value="' + esc(n.name || "") +
      '" placeholder="未命名" onchange="saveNodeName(&#39;' + id + '&#39;)"' +
      ' onkeydown="if (event.key === &#39;Enter&#39;) this.blur()"></td>' +
      '<td id="nd-state-' + id + '">' + nodeStateHTML(n) + "</td>" +
      '<td id="nd-host-' + id + '">' + hostCell(n) + "</td>" +
      '<td id="nd-ver-' + id + '">' + nodeVersionHTML(n, controllerVersion) + "</td>" +
      '<td><input class="form-control form-control-sm node-num" type="number" min="1" max="1000" id="w-' + id + '" value="' + (n.weight || 100) + '"></td>' +
      '<td><input class="form-control form-control-sm node-num" type="number" min="0" max="4096" id="m-' + id + '" value="' + (n.maxTasks || 0) + '"></td>' +
      '<td id="nd-tasks-' + id + '">' + (n.tasks || 0) + "</td>" +
      '<td id="nd-err-' + id + '">' + (n.errors || 0) + "</td>" +
      '<td id="nd-frz-' + id + '">' + (n.freezes ? '<span class="badge bg-red-lt">' + n.freezes + "</span>" : "0") + "</td>" +
      '<td id="nd-inflight-' + id + '">' + (n.inflight || 0) + "</td>" +
      '<td id="nd-act-' + id + '">' + nodeActionsHTML(n) + "</td></tr>";
  }).join("");
}

function patchNodeRow(n, controllerVersion) {
  setCellHTML("nd-state-" + n.id, nodeStateHTML(n));
  setCellHTML("nd-host-" + n.id, hostCell(n));
  setCellHTML("nd-ver-" + n.id, nodeVersionHTML(n, controllerVersion));
  setCellHTML("nd-tasks-" + n.id, String(n.tasks || 0));
  setCellHTML("nd-err-" + n.id, String(n.errors || 0));
  setCellHTML("nd-frz-" + n.id, n.freezes ? '<span class="badge bg-red-lt">' + n.freezes + "</span>" : "0");
  setCellHTML("nd-inflight-" + n.id, String(n.inflight || 0));
  setCellHTML("nd-act-" + n.id, nodeActionsHTML(n));
}

// setCellHTML 只在内容真的变化时写 DOM，避免每 5 秒一次的无意义回流。
function setCellHTML(id, html) {
  const el = document.getElementById(id);
  if (el && el.innerHTML !== html) el.innerHTML = html;
}

// reloadNodes 强制重建节点表，用于放弃未保存的权重修改，
// 或者别的管理员改过节点参数后同步本页。
function reloadNodes() {
  nodeRowKey = "\u0000";
  load();
}

function renderTargets(metrics) {
  const targets = metrics.targets || [];
  if (!renderIfChanged("targets", targets)) return;
  document.getElementById("targets").innerHTML = targets.length
    ? targets.map(function (t) {
        return "<tr><td class=\"mono\">" + esc(t.host) + "</td><td>" + t.requests + "</td><td>" +
          t.errors + "</td><td>" + (t.flagged ? '<span class="badge bg-yellow-lt">' + t.flagged + "</span>" : "0") +
          "</td><td>" + (t.lastStatus || "—") + '</td><td class="text-secondary">' + esc(t.lastSeen) + "</td></tr>";
      }).join("")
    : '<tr><td colspan="6" class="text-secondary">最近没有请求</td></tr>';
}

function renderOutcomes(metrics) {
  const outcomes = Object.keys(metrics.outcomes || {}).map(function (key) {
    return [key, metrics.outcomes[key]];
  }).sort(function (a, b) { return b[1] - a[1]; });
  if (!renderIfChanged("outcomes", outcomes)) return;
  document.getElementById("outcomes").innerHTML = outcomes.length
    ? outcomes.map(function (entry) {
        return "<tr><td>" + esc(OUTCOME_LABELS[entry[0]] || entry[0]) + '</td><td class="text-end">' + entry[1] + "</td></tr>";
      }).join("")
    : '<tr><td colspan="2" class="text-secondary">暂无数据</td></tr>';
}

function renderEvents(metrics) {
  const events = metrics.events || [];
  if (!renderIfChanged("events", events)) return;
  document.getElementById("events").innerHTML = events.length
    ? events.slice(0, 50).map(function (e) {
        const label = (OUTCOME_LABELS[e.outcome] || e.outcome) + (e.flagged ? " · 需重登" : "");
        const node = e.node ? esc(e.node) : '<span class="text-secondary">本机</span>';
        return "<tr><td>" + esc(e.at) + "</td><td>" + esc(e.account || "—") + "</td><td>" +
          esc(e.host) + '</td><td class="mono">' + esc(e.path) + "</td><td>" + node +
          "</td><td>" + (e.status || "—") + "</td><td>" + (e.millis || 0) + " ms</td><td>" +
          esc(label) + "</td><td>" + errorCell(e.error) + "</td></tr>";
      }).join("")
    : '<tr><td colspan="9" class="text-secondary">最近没有异常</td></tr>';
}

function showCommand(id, command) {
  const box = document.getElementById("nodeToken");
  box.style.display = "block";
  box.dataset.command = command || "";
  box.innerHTML = '<div class="mb-1">节点 ' + esc(id) +
    " 的一键安装命令（含令牌，只显示这一次）：</div>" +
    '<div class="mono" style="white-space:pre-wrap;word-break:break-all">' + esc(command || "") + "</div>" +
    '<button class="btn btn-sm btn-outline-primary mt-2" onclick="copyCommand()">复制命令</button>';
}

function copyCommand() {
  const box = document.getElementById("nodeToken");
  const command = box.dataset.command || "";
  if (navigator.clipboard && command) {
    navigator.clipboard.writeText(command);
    document.getElementById("nodeHint").textContent = "命令已复制";
  }
}

async function nodeAction(action, id) {
  if (action === "delete" && !confirm("删除节点 " + id + "？在线 agent 会立即断开。")) return;
  const response = await fetch("/__admin__/api/nodes/action", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ action: action, id: id })
  });
  const result = await response.json();
  if (!response.ok) {
    document.getElementById("nodeHint").textContent = result.error || "操作失败";
    return;
  }
  document.getElementById("nodeHint").textContent = "已执行：" + action;
  if (result.command) showCommand(result.id || id, result.command);
  load();
}

// saveNodeName 在名称输入框失去焦点时保存。按回车会先触发 blur，再走这里。
async function saveNodeName(id) {
  const input = document.getElementById("n-" + id);
  if (!input) return;
  const name = (input.value || "").trim();
  if (name === input.defaultValue) return;
  const response = await fetch("/__admin__/api/nodes/action", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ action: "update", id: id, name: name })
  });
  const result = await response.json();
  if (!response.ok) {
    input.value = input.defaultValue;
    document.getElementById("nodeHint").textContent = result.error || "改名失败";
    return;
  }
  input.value = name;
  input.defaultValue = name;
  document.getElementById("nodeHint").textContent = name ? "名称已改为 " + name : "名称已清空";
}

async function saveNodeLimits(id) {
  const weight = Number((document.getElementById("w-" + id) || {}).value || 100);
  const maxTasks = Number((document.getElementById("m-" + id) || {}).value || 0);
  const response = await fetch("/__admin__/api/nodes/action", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ action: "update", id: id, weight: weight, maxTasks: maxTasks })
  });
  const result = await response.json();
  const hint = document.getElementById("nodeHint");
  if (!response.ok) {
    hint.textContent = result.error || "保存失败";
    return;
  }
  hint.textContent = "已保存 " + id + " 的权重与上限";
  load();
}

async function createNode() {
  const id = (document.getElementById("nodeId").value || "").trim();
  const name = (document.getElementById("nodeName").value || "").trim();
  const hint = document.getElementById("nodeHint");
  if (!id) { hint.textContent = "请输入节点 ID"; return; }
  const response = await fetch("/__admin__/api/nodes/action", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ action: "create", id: id, name: name })
  });
  const result = await response.json();
  if (!response.ok) { hint.textContent = result.error || "创建失败"; return; }
  hint.textContent = "已创建 " + id;
  document.getElementById("nodeId").value = "";
  document.getElementById("nodeName").value = "";
  if (result.command) showCommand(id, result.command);
  load();
}

async function addAllow() {
  const input = document.getElementById("allowValue");
  const hint = document.getElementById("allowHint");
  const value = (input.value || "").trim();
  if (!value) { hint.textContent = "请输入条目"; return; }
  const response = await fetch("/__admin__/api/allowlist", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ action: "add", value: value })
  });
  const result = await response.json();
  if (!response.ok) { hint.textContent = result.error || "添加失败"; return; }
  hint.textContent = "已添加";
  input.value = "";
  renderAllowlist(result);
}

async function removeAllow(value) {
  const response = await fetch("/__admin__/api/allowlist", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ action: "remove", value: value })
  });
  const result = await response.json();
  if (!response.ok) { document.getElementById("allowHint").textContent = result.error || "删除失败"; return; }
  document.getElementById("allowHint").textContent = "已删除";
  renderAllowlist(result);
}

async function kick(id) {
  await fetch("/__admin__/api/kick?id=" + encodeURIComponent(id), { method: "POST" });
  load();
}

async function purge(minutes) {
  await fetch("/__admin__/api/purge?older=" + minutes + "m", { method: "POST" });
  load();
}

function switchPage(name) {
  // 只切内容区：导航链接自己也带 data-page，不能一起隐藏，否则 tab 会消失。
  document.querySelectorAll("[data-page]:not(.nav-link)").forEach(function (el) {
    el.style.display = el.getAttribute("data-page") === name ? "" : "none";
  });
  document.querySelectorAll("#mainTabs .nav-link").forEach(function (link) {
    link.classList.toggle("active", link.getAttribute("data-page") === name);
  });
  location.hash = name;
}

document.querySelectorAll("#mainTabs .nav-link").forEach(function (link) {
  link.addEventListener("click", function (event) {
    event.preventDefault();
    switchPage(link.getAttribute("data-page"));
  });
});

document.querySelectorAll("#rangeTabs [data-range]").forEach(function (button) {
  button.addEventListener("click", function () {
    metricsRange = button.getAttribute("data-range");
    document.querySelectorAll("#rangeTabs [data-range]").forEach(function (item) {
      item.classList.toggle("active", item === button);
    });
    load();
  });
});

document.querySelectorAll("#kindTabs [data-kind]").forEach(function (button) {
  button.addEventListener("click", function () {
    sessionKind = button.getAttribute("data-kind");
    document.querySelectorAll("#kindTabs [data-kind]").forEach(function (item) {
      item.classList.toggle("active", item === button);
    });
    sessionPage = 0;
    renderSessions();
  });
});

bindChartHover();
load();
switchPage((location.hash || "#dashboard").slice(1) || "dashboard");
// 定时拉数据，只更新展示用的数字，不重建表单、不覆盖输入。
setInterval(load, 5000);
// 切回标签页时立即补一次，避免看到的是离开前的旧值。
document.addEventListener("visibilitychange", function () {
  if (document.visibilityState === "visible") load();
});
</script>
</body>
</html>`
