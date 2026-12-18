/**
 * SSH 连接错误的统一话术。
 *
 * 引擎把 Go 的底层错误原样带出来（`ssh: 连接 10.1.117.17:22 失败（超时 5s）: dial tcp …: i/o timeout`），
 * 直接铺到界面上既难读又吓人，还会把 axios 的 `Request failed with status code 500` 混进来。
 * 这里把常见失败归成「标题 / 原因 / 建议」三段，原始错误保留在折叠区，出问题时还能拿去搜。
 */

export type SshErrorInfo = {
  /** 一句话结论，如「连接超时」 */
  title: string;
  /** 目标地址，能从错误文本里解析出来就带上 */
  target?: string;
  /** 具体原因，人话 */
  reason: string;
  /** 建议动作 */
  hint: string;
  /** 原始错误，折叠展示 */
  raw: string;
};

const ADDR_RE = /((?:\d{1,3}\.){3}\d{1,3}|\[[0-9a-fA-F:]+\]|[a-zA-Z0-9_.-]+):(\d{1,5})/;

function pickTarget(raw: string): string | undefined {
  const m = raw.match(ADDR_RE);
  return m ? `${m[1]}:${m[2]}` : undefined;
}

function stripPrefix(raw: string): string {
  return raw.replace(/^ssh:\s*/, "").replace(/^Error:\s*/, "").trim();
}

/** 把任意来源的错误文本（引擎 JSON / axios / WebSocket 控制帧）翻成人话 */
export function describeSshError(input: unknown): SshErrorInfo {
  const raw = String(input ?? "").trim();
  const lower = raw.toLowerCase();
  const target = pickTarget(raw);
  const has = (...keys: string[]) => keys.some((k) => lower.includes(k.toLowerCase()));

  const build = (title: string, reason: string, hint: string): SshErrorInfo => ({
    title,
    target,
    reason,
    hint,
    raw,
  });

  // 引擎自己挂了 / 网关层错误：和 SSH 无关，别让用户去查密码
  if (/status code (500|502|503|504)/.test(lower) || has("bad gateway")) {
    return build(
      "引擎没能完成请求",
      "本地引擎服务返回了错误，不是远端 SSH 的问题",
      "查看 logs/engine.err 里的最近几行，必要时重启引擎"
    );
  }

  if (has("unable to authenticate", "no supported methods", "permission denied", "认证失败")) {
    return build(
      "认证失败",
      "服务器拒绝了这组用户名 / 密码（或密钥）",
      "核对用户名与密码；若服务器关闭了密码登录，需要改用密钥认证"
    );
  }

  if (has("handshake failed", "协议握手")) {
    return build(
      "SSH 握手失败",
      "TCP 已连通，但对方不像是一个 SSH 服务",
      "确认端口填的是 SSH 端口（默认 22），以及服务器允许的加密算法"
    );
  }

  if (has("no more sessions", "maxsessions", "max sessions")) {
    return build(
      "会话数已达上限",
      "sshd 限制了同一连接的最大会话数（MaxSessions 默认 10）",
      "关掉不用的终端标签页重试，或调大服务器 sshd_config 的 MaxSessions"
    );
  }

  if (has("connection refused")) {
    return build(
      "连接被拒绝",
      "目标端口能到达，但没有服务在监听",
      "确认 sshd 已启动、端口号正确；容器里还需要检查端口映射"
    );
  }

  if (has("no route to host", "network is unreachable")) {
    return build(
      "网络不可达",
      "本机到目标网段没有可用路由",
      "检查 VPN / 专线是否连接，以及目标网段是否在可达范围内"
    );
  }

  if (has("no such host", "server misbehaving", "lookup")) {
    return build(
      "主机名解析失败",
      "这个主机名在 DNS 上查不到",
      "改用 IP 地址，或检查本机 DNS 配置"
    );
  }

  if (has("i/o timeout", "dial tcp", "超时", "timeout")) {
    const sec = raw.match(/超时\s*(\d+)\s*s/)?.[1];
    return build(
      "连接超时",
      sec
        ? `目标主机在 ${sec} 秒内没有响应，通常是网络不通或被防火墙丢包`
        : "目标主机在超时时间内没有响应，通常是网络不通或被防火墙丢包",
      "确认主机在线、端口放行（安全组 / firewalld / ufw），跨国链路可适当加大拨号超时"
    );
  }

  if (has("connection lost", "broken pipe", "connection reset", "use of closed network connection")) {
    return build(
      "连接中断",
      "已经建立的 SSH 连接被对端关闭或网络闪断",
      "直接重试即可；频繁出现的话检查网络稳定性与服务器负载"
    );
  }

  if (has("rejected", "connect failed", "open failed")) {
    return build(
      "服务端拒绝了连接",
      "sshd 接受了 TCP，但没能为该会话建立通道",
      "多半是会话数或资源限制，稍后重试；持续失败请查看服务器 /var/log/auth.log"
    );
  }

  return build(
    "连接失败",
    stripPrefix(raw) || "未收到更多信息",
    "可展开原始错误查看细节，或到引擎日志里找对应时间点的记录"
  );
}

/** 只要一句话时用这个：`连接超时 · 10.1.117.17:22` */
export function sshErrorBrief(input: unknown): string {
  const e = describeSshError(input);
  return e.target ? `${e.title} · ${e.target}` : e.title;
}
