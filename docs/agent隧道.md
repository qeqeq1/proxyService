# agent 隧道

多出口的数据面。agent 只负责建立 TCP 连接和搬运字节，不解析 HTTP，也看不到 TLS 之后的内容。

## 为什么改

旧实现是「controller 把请求序列化成 JSON，agent 重建请求并执行」。这样做有两个问题：

1. **agent 能看到明文**：cookie、登录表单、课表内容全部经过它。agent 可以放在不受自己控制的机器上时，等于把用户凭据交给对方。
2. **开销大**：请求和响应各做一次 base64（膨胀 33%）与 JSON 编解码，大响应尤其明显。

## 现在的做法

```
agent 主动连 controller（NAT 后也能用）
       │
       └── GET /__agent__/tunnel   Upgrade: njust-yamux
           带 X-Node-ID / X-Node-Token / X-Node-Version
           controller 回 101 Switching Protocols，之后这条连接交给 yamux
```

一条 yamux 会话承载所有上游连接。controller 每需要一个 TCP 连接，就在会话上开一条流：

```
controller → agent   "bkjw.njust.edu.cn:443\n"
agent → controller   "OK\n"        （dial 失败则 "ERR <原因>\n"）
之后双向 io.Copy
```

TLS 在 controller 与上游之间完成，agent 转发的是 TLS 记录。它拿不到 cookie，也无法伪造响应：改动任何字节都会让 controller 侧的证书校验或 GCM 校验失败。

## 弱设备上的取舍

```
yamux 日志        关闭
保活间隔          20 秒
单流窗口          512 KB（默认 256 KB 到 1 MB，取小值减少每流缓冲）
接收 backlog      128
连接数            每个 agent 一条，不是每条上游一条
```

agent 侧每个流是一个 goroutine 加两处 `io.Copy`，Go 在 Linux 上对 TCP 会走 `splice`，用户态不复制数据。一块百元级的 ARM 板跑几十并发没有压力。

## 控制面仍在 poll 上

隧道只承载数据。心跳、版本上报、升级指令仍然走原来的 `POST /__agent__/poll`：

- `poll` 返回心跳或升级指令，不再返回任务
- 升级仍在 poll 响应里下发，agent 验签后替换自身并退出

这样升级通道和数据通道分开，隧道断了也不影响节点被收回或升级。

## 冻结判定

响应在 controller 解密，所以冻结检测也在 controller：

```
detectFrozenPage(响应体) 命中「冻结/拦截 + IPv4」
  → 摘掉这一跳实际使用的节点（粘性绑定，Pick 返回的就是它）
  → 原文落盘，后台可查
```

agent 不参与判定，也就无法通过伪造响应让某个节点被误判。

## 迁移说明

旧的 JSON 派发模式（`sendViaNode`、`handleAgentResult`、`handleAgentStarted`）仍然保留在代码里，但隧道模式下不会被调用。新部署只需要 `--node-token`，不需要 `--agent-mode=controller`：多出口由后台开关控制。

agent 参数不变，仍然是：

```bash
njust-proxy --agent-mode=agent \
  --controller-url https://proxy-sh.njust.store \
  --node-id bj-1 --node-token <令牌>
```

## 反向代理

隧道走 WebSocket 升级，不用 CONNECT。CONNECT 是正向代理语义，nginx 的 HTTP
模块直接回 400，只有编译第三方模块或走 stream 层才能过；Upgrade 是反代普遍
支持的，配置三行即可。

站点的 `location` 里需要放开升级并关掉缓冲：

```nginx
location /__agent__/tunnel {
    proxy_pass http://127.0.0.1:8082;
    proxy_http_version 1.1;
    proxy_set_header Upgrade $http_upgrade;
    proxy_set_header Connection "upgrade";
    proxy_read_timeout 3600s;
    proxy_buffering off;
}
```

`proxy_read_timeout` 必须放大，隧道空闲超过 60 秒会被默认值切断。升级完成后
这条连接是长连接，nginx 不会再看 HTTP 语义。
