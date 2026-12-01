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
  .ua-cell { max-width: 280px; }
  .ua-text { display: block; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; cursor: pointer; }
  .ua-text.expanded { white-space: normal; word-break: break-all; }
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

  <div class="page-wrapper">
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
              <div class="card-header"><h3 class="card-title">每分钟请求</h3>
                <div class="card-actions text-secondary small">蓝 请求 / 红 异常</div></div>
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
            <div class="card-actions text-secondary small">先登记节点，agent 才能上线</div>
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
                  <th>任务</th><th>异常</th><th>冻结</th><th>在途</th><th class="w-1"></th></tr></thead>
                <tbody id="nodes"><tr><td colspan="10" class="text-secondary">还没有添加节点</td></tr></tbody>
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
            <input id="sessionFilter" class="form-control form-control-sm mb-2"
                   placeholder="按学号、IP、会话或 UA 过滤" oninput="sessionPage=0;renderSessions()">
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
            <h3 class="card-title">设置</h3>
            <div class="card-actions text-secondary small">保存后即时生效，不需要重启</div>
          </div>
          <div class="card-body">
            <label class="form-label">对外地址（生成 agent 一键命令时使用）</label>
            <div class="input-group mb-2">
              <input id="settingPublicUrl" class="form-control" placeholder="https://proxy.example.com" autocomplete="off">
              <button class="btn btn-primary" onclick="saveSettings()">保存</button>
            </div>
            <div class="form-text text-secondary mb-3" id="settingHint"></div>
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
            <h3 class="card-title">冻结记录</h3>
            <div class="card-actions text-secondary small">命中冻结页时保存原文，保留最近 100 条或 30 天</div>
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
                <thead><tr><th>时间</th><th>目标</th><th>路径</th><th>状态</th><th>类型</th></tr></thead>
                <tbody id="events"><tr><td colspan="5" class="text-secondary">最近没有异常</td></tr></tbody>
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

function chartTwo(values, errors, colorA, colorB) {
  const width = 720, height = 120, max = Math.max(1, ...values, ...errors);
  const step = values.length > 1 ? width / (values.length - 1) : width;
  const line = function (series, color) {
    const points = series.map(function (value, index) {
      const x = (index * step).toFixed(1);
      const y = (height - (value / max) * (height - 8)).toFixed(1);
      return x + "," + y;
    }).join(" ");
    return '<polyline fill="none" stroke="' + color + '" stroke-width="1.5" points="' + points + '"></polyline>';
  };
  return '<svg viewBox="0 0 ' + width + " " + height + '" style="width:100%;height:120px">' +
    line(values, colorA) + line(errors, colorB) + "</svg>";
}

function chartOne(values, color) {
  const width = 360, height = 90, max = Math.max(1, ...values);
  const step = values.length > 1 ? width / (values.length - 1) : width;
  const points = values.map(function (value, index) {
    return (index * step).toFixed(1) + "," + (height - (value / max) * (height - 6)).toFixed(1);
  }).join(" ");
  return '<svg viewBox="0 0 ' + width + " " + height + '" style="width:100%;height:90px">' +
    '<polyline fill="none" stroke="' + color + '" stroke-width="1.5" points="' + points + '"></polyline></svg>';
}

function card(label, value, warn, sub) {
  return '<div class="col-sm-6 col-lg-3"><div class="card"><div class="card-body">' +
    '<div class="text-secondary small">' + esc(label) + "</div>" +
    '<div class="metric' + (warn ? " warn" : "") + '">' + esc(value) + "</div>" +
    (sub ? '<div class="metric-sub">' + esc(sub) + "</div>" : "") +
    "</div></div></div>";
}

let sessionRows = [];
let sessionPage = 0;
const SESSION_PAGE_SIZE = 20;

async function load() {
  try {
    await loadInner();
  } catch (error) {
    document.getElementById("updated").textContent = "刷新失败：" + (error && error.message ? error.message : error);
  }
}

async function loadInner() {
  const [status, data, metrics, nodes, allowlist, freezes, settings, system] = await Promise.all([
    fetch("/__admin__/api/status").then(function (r) { return r.json(); }),
    fetch("/__admin__/api/sessions").then(function (r) { return r.json(); }),
    fetch("/__admin__/api/metrics").then(function (r) { return r.json(); }),
    fetch("/__admin__/api/nodes").then(function (r) { return r.json(); }),
    fetch("/__admin__/api/allowlist").then(function (r) { return r.json(); }),
    fetch("/__admin__/api/freezes").then(function (r) { return r.json(); }),
    fetch("/__admin__/api/settings").then(function (r) { return r.json(); }),
    fetch("/__admin__/api/system").then(function (r) { return r.json(); })
  ]);

  const store = status.store || {};
  const latency = metrics.latency || {};
  const total = metrics.totalRequests || 0;
  const errorRate = total > 0 ? ((metrics.totalErrors || 0) * 100 / total) : 0;

  document.getElementById("versionBadge").textContent = status.version || "-";
  document.getElementById("cards").innerHTML =
    card("内存会话", (status.sessions || 0) + " / " + (status.maxSessions || "-")) +
    card("凭据库条目", (store.entries || 0) + " / " + (store.maxEntries || "-")) +
    card("即将过期", (store.expiringSoon || 0) + " 条", (store.expiringSoon || 0) > 0) +
    card("近 60 分钟请求", total) +
    card("错误率", errorRate.toFixed(1) + "%", errorRate >= 20) +
    card("p95 耗时", (latency.p95 || 0) + " ms") +
    card("会话状态", metrics.suspected ? "多次需重登" : "正常", metrics.suspected) +
    card("加密", store.encrypted ? "AES-GCM" : "明文", !store.encrypted);

  const series = metrics.series || [];
  document.getElementById("chartReq").innerHTML = chartTwo(
    series.map(function (p) { return p.requests; }),
    series.map(function (p) { return p.errors; }),
    "#206bc4", "#d63939");
  document.getElementById("chartLat").innerHTML = chartOne(
    series.map(function (p) { return p.avgMs; }), "#2fb344");
  document.getElementById("latSummary").textContent =
    "p50 " + (latency.p50 || 0) + " ms · p95 " + (latency.p95 || 0) +
    " ms · 最大 " + (latency.max || 0) + " ms · 样本 " + (latency.count || 0) +
    (metrics.flagged ? " · 累计需重登 " + metrics.flagged + " 次" : "");

  renderAllowlist(allowlist);
  renderAudit(allowlist.audit || []);
  renderFreezes(freezes.items || []);
  renderSettings(settings);
  renderSystem(system);
  renderNodes(nodes.nodes || [], status.version);
  renderTargets(metrics);
  renderOutcomes(metrics);
  renderEvents(metrics);

  sessionRows = data.sessions || [];
  renderSessions();
  document.getElementById("updated").textContent =
    "更新于 " + new Date().toLocaleTimeString() + " · 运行 " + status.uptime;
}

function renderSessions() {
  const tbody = document.getElementById("rows");
  const pager = document.getElementById("pager");
  const keyword = (document.getElementById("sessionFilter").value || "").trim().toLowerCase();
  const visible = keyword
    ? sessionRows.filter(function (r) {
        return [r.account, r.remoteIp, r.id, r.userAgent]
          .some(function (field) { return String(field || "").toLowerCase().indexOf(keyword) >= 0; });
      })
    : sessionRows;
  const total = visible.length;
  const pages = Math.max(1, Math.ceil(total / SESSION_PAGE_SIZE));
  if (sessionPage > pages - 1) sessionPage = pages - 1;
  if (sessionPage < 0) sessionPage = 0;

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
      '<td class="ua-cell"><span class="ua-text" title="' + esc(r.userAgent || "") +
      '" onclick="this.classList.toggle(\'expanded\')">' + esc(r.userAgent || "—") + "</span></td>" +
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
  document.getElementById("sysCpuChart").innerHTML =
    chartOne(history.map(function (p) { return p.cpu; }), "#f59f00") +
    '<div class="text-secondary small">CPU 使用率（最近 4 分钟）</div>';
  document.getElementById("sysNetChart").innerHTML =
    chartTwo(history.map(function (p) { return p.rxKBs; }),
             history.map(function (p) { return p.txKBs; }), "#206bc4", "#2fb344") +
    '<div class="text-secondary small">网络 蓝 下载 / 绿 上传</div>';
}

function renderSettings(data) {
  data = data || {};
  document.getElementById("settingPublicUrl").value = data.publicUrl || "";
  const ro = data.readOnly || {};
  document.getElementById("settingReadOnly").innerHTML =
    '<div class="col-md-3">会话 TTL：' + esc(ro.sessionTtl || "-") + "</div>" +
    '<div class="col-md-3">凭据 TTL：' + esc(ro.credentialTtl || "-") + "</div>" +
    '<div class="col-md-3">学号限速：' + esc(ro.accountRate || 0) + " 次/秒</div>" +
    '<div class="col-md-3">节点限速：' + esc(ro.nodeRate || 0) + " 次/秒</div>" +
    '<div class="col-md-3">排队上限：' + esc(ro.queueMaxWait || "-") + "</div>" +
    '<div class="col-md-9">配置库：<span class="mono">' + esc(ro.configPath || "-") + "</span></div>";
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
  renderSettings(result);
}

function renderFreezes(items) {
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
  document.getElementById("audit").innerHTML = entries.length
    ? entries.slice(0, 50).map(function (entry) {
        return "<tr><td class=\"text-secondary\">" + esc(entry.at) + "</td><td>" +
          esc(OUTCOME_LABELS[entry.action] || entry.action) + "</td><td>" +
          esc(entry.user || "—") + '</td><td class="mono">' + esc(entry.detail || "—") + "</td></tr>";
      }).join("")
    : '<tr><td colspan="4" class="text-secondary">暂无记录</td></tr>';
}

function renderAllowlist(data) {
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

function renderNodes(rows, controllerVersion) {
  document.getElementById("nodes").innerHTML = rows.length
    ? rows.map(function (n) {
        let state;
        if (!n.enabled) state = '<span class="badge bg-red-lt">已禁用</span>';
        else if (!n.online) state = '<span class="badge bg-yellow-lt">未上线</span>';
        else if (n.state === "draining") state = '<span class="badge bg-yellow-lt">降级 ' + esc(n.drainUntil || "") + "</span>";
        else state = '<span class="badge bg-green-lt">正常</span>';

        const version = n.version && n.version !== controllerVersion
          ? '<span class="badge bg-red-lt" title="与 controller 版本不一致">' + esc(n.version) + "</span>"
          : esc(n.version || "—");
        const toggle = n.enabled
          ? '<button class="btn btn-sm btn-outline-warning" onclick="nodeAction(\'disable\',\'' + esc(n.id) + "')\">禁用</button>"
          : '<button class="btn btn-sm btn-outline-success" onclick="nodeAction(\'enable\',\'' + esc(n.id) + "')\">启用</button>";

        return "<tr><td class=\"mono\">" + esc(n.id) + "</td><td>" + esc(n.name || "—") + "</td><td>" +
          state + "</td><td>" + esc(n.publicIp || "—") + "</td><td>" + version + "</td><td>" +
          (n.tasks || 0) + "</td><td>" + (n.errors || 0) + "</td><td>" +
          (n.freezes ? '<span class="badge bg-red-lt">' + n.freezes + "</span>" : "0") +
          "</td><td>" + (n.inflight || 0) + "</td><td>" + toggle +
          ' <button class="btn btn-sm btn-outline-secondary" onclick="nodeAction(\'rotate\',\'' +
          esc(n.id) + "')\">重置令牌</button>" +
          ' <button class="btn btn-sm btn-outline-danger" onclick="nodeAction(\'delete\',\'' +
          esc(n.id) + "')\">删除</button></td></tr>";
      }).join("")
    : '<tr><td colspan="10" class="text-secondary">还没有添加节点</td></tr>';
}

function renderTargets(metrics) {
  const targets = metrics.targets || [];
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
  document.getElementById("outcomes").innerHTML = outcomes.length
    ? outcomes.map(function (entry) {
        return "<tr><td>" + esc(OUTCOME_LABELS[entry[0]] || entry[0]) + '</td><td class="text-end">' + entry[1] + "</td></tr>";
      }).join("")
    : '<tr><td colspan="2" class="text-secondary">暂无数据</td></tr>';
}

function renderEvents(metrics) {
  const events = metrics.events || [];
  document.getElementById("events").innerHTML = events.length
    ? events.slice(0, 50).map(function (e) {
        const label = (OUTCOME_LABELS[e.outcome] || e.outcome) + (e.flagged ? " · 需重登" : "");
        return "<tr><td>" + esc(e.at) + "</td><td>" + esc(e.host) + '</td><td class="mono">' +
          esc(e.path) + "</td><td>" + (e.status || "—") + "</td><td>" + esc(label) + "</td></tr>";
      }).join("")
    : '<tr><td colspan="5" class="text-secondary">最近没有异常</td></tr>';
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
  document.querySelectorAll("[data-page]").forEach(function (el) {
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

load();
switchPage((location.hash || "#dashboard").slice(1) || "dashboard");
setInterval(load, 5000);
</script>
</body>
</html>`
