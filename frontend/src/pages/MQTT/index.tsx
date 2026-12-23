import { toastError } from "../../lib/toast";
import { isOfflineError } from "../../lib/offline";
import ConnOffline from "../../components/ui/ConnOffline";
import { useEffect, useRef, useState } from "react";
import { useParams } from "react-router-dom";
import { ChevronDown, RotateCcw, Send } from "lucide-react";
import { App, Button, Checkbox, Input, InputNumber, Select, Tabs, Tag } from "antd";
import { useConnectionStore } from "../../stores/connectionStore";
import ConnBar from "../../components/ui/ConnBar";
import {
  mqttClients,
  mqttSubscriptions,
  mqttTopics,
  mqttPublish,
  mqttStartBatch,
  mqttGetBatch,
  mqttCancelBatch,
} from "../../api/mqtt";
import {
  type BatchJob,
  openBatchStream,
  awaitBatchTerminal,
  BatchWaitError,
  BATCH_STREAM_RECONNECT_GRACE_MS,
} from "../../api/batch";

type Row = Record<string, unknown>;

export default function MQTTPage() {
  const { message } = App.useApp();
  const { connId } = useParams<{ connId: string }>();
  const conn = useConnectionStore((s) => s.connections.find((c) => c.id === connId));
  const [topics, setTopics] = useState<Row[]>([]);
  const [clients, setClients] = useState<Row[]>([]);
  const [subs, setSubs] = useState<Row[]>([]);
  /** 目标服务不可达：内容区直接显示离线空态，不展开原因 */
  const [offline, setOffline] = useState(false);
  const [pubTopic, setPubTopic] = useState("");
  const [pubPayload, setPubPayload] = useState("");
  const [pubQos, setPubQos] = useState(0);
  const [pubRetain, setPubRetain] = useState(false);
  const [pubAdvOpen, setPubAdvOpen] = useState(false);
  const [pubCount, setPubCount] = useState(1);
  const [pubRate, setPubRate] = useState(0);

  // 批量投递 / 循环发送：后台任务在后端，进度靠轮询；循环定时器在前端，关页即停
  const [loopMode, setLoopMode] = useState(false);
  const [loopCfg, setLoopCfg] = useState({
    intervalSec: 5,
    totalLimit: 1000,
    maxRounds: 0,
    failLimit: 5,
  });
  const [loopStat, setLoopStat] = useState({
    running: false,
    rounds: 0,
    sent: 0,
    failed: 0,
    reason: "",
  });
  const [batchJob, setBatchJob] = useState<BatchJob | null>(null);
  const [batchStarting, setBatchStarting] = useState(false);
  const loopToken = useRef<{ stop: boolean; ac: AbortController; unmounted: boolean } | null>(null);

  const reloadAll = () => {
    if (!connId) return;
    const note = (e: unknown) => {
      if (isOfflineError(e)) setOffline(true);
      else toastError(e);
    };
    mqttTopics(connId).then(setTopics).catch(note);
    mqttClients(connId).then(setClients).catch(note);
    mqttSubscriptions(connId).then(setSubs).catch(note);
  };

  useEffect(() => {
    setOffline(false);
    reloadAll();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [connId]);

  // 页面卸载时停掉前端循环并中止等待（只关闭前端 SSE/定时器，后端正在跑的那一轮仍会自然结束）
  useEffect(() => {
    return () => {
      const t = loopToken.current;
      if (!t) return;
      t.unmounted = true;
      t.stop = true;
      t.ac.abort();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // 批量任务运行中经 SSE 推送进度；断线自动重连，终态后流自动关闭
  useEffect(() => {
    if (!connId || !batchJob || batchJob.status !== "running") return;
    const close = openBatchStream("mqtt", connId, batchJob.id, setBatchJob, {
      reconnectGraceMs: BATCH_STREAM_RECONNECT_GRACE_MS,
      onError: (info) => {
        if (!info.willRetry) {
          toastError(
            "批量任务进度连接已断开，无法确认任务结果；任务可能仍在后台执行，请稍后刷新状态"
          );
        }
      },
    });
    return close;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [connId, batchJob?.id, batchJob?.status]);

  if (!connId || !conn) {
    return <div className="p-8 text-sm text-content-muted">连接不存在或未配置</div>;
  }

  if (offline) {
    return (
      <div className="flex h-full flex-col">
        <ConnBar conn={conn} />
        <ConnOffline onRetry={reloadAll} />
      </div>
    );
  }

  // 可中止的延时：取消/卸载时立即醒来，不把定时器留在后台
  const sleep = (ms: number, signal?: AbortSignal) =>
    new Promise<void>((r) => {
      if (signal?.aborted) {
        r();
        return;
      }
      const done = () => {
        window.clearTimeout(timer);
        signal?.removeEventListener("abort", done);
        r();
      };
      const timer = window.setTimeout(done, ms);
      signal?.addEventListener("abort", done, { once: true });
    });
  const errText = (e: unknown): string => (e instanceof Error ? e.message : String(e));

  const buildBatchReq = (count: number) => ({
    topic: pubTopic.trim(),
    payload: pubPayload,
    qos: pubQos,
    retain: pubRetain,
    count,
    rate: pubRate,
  });

  const publish = () => {
    if (!pubTopic.trim() || !pubPayload.trim()) {
      message.warning("请输入主题与消息内容");
      return;
    }
    mqttPublish(connId, pubTopic.trim(), pubPayload, pubQos, pubRetain)
      .then(() => {
        message.success("已发布");
        setPubPayload("");
      })
      .catch((e) => toastError("发布失败", e));
  };

  // 启动一个后台批量投递任务，返回任务快照；失败返回 null。
  const runBatch = async (): Promise<BatchJob | null> => {
    if (!pubTopic.trim() || !pubPayload.trim()) {
      message.warning("请输入主题与消息内容");
      return null;
    }
    setBatchStarting(true);
    try {
      const job = await mqttStartBatch(connId, buildBatchReq(pubCount));
      setBatchJob(job);
      return job;
    } catch (e) {
      toastError("启动批量投递失败", e);
      return null;
    } finally {
      setBatchStarting(false);
    }
  };

  const stopLoop = () => {
    const t = loopToken.current;
    if (!t) return;
    t.stop = true;
    t.ac.abort();
  };

  // 循环发送：每轮投一个后台任务、SSE 等到终态、按终止条件决定是否进入下一轮。
  // 定时器完全在前端，页面卸载/刷新即中止；"停止循环"会取消当前这一轮的后台任务。
  const runLoop = async () => {
    if (!pubTopic.trim() || !pubPayload.trim()) {
      message.warning("请输入主题与消息内容");
      return;
    }
    const cfg = { ...loopCfg };
    const ac = new AbortController();
    const token = { stop: false, ac, unmounted: false };
    loopToken.current = token;
    let rounds = 0;
    let sent = 0;
    let failed = 0;
    let failStreak = 0;
    setLoopStat({ running: true, rounds: 0, sent: 0, failed: 0, reason: "" });

    // 用户主动停止：释放 running 并取消当前后台任务；取消失败要提示，不能静默吞掉
    const stopNow = async (jobId: string) => {
      setLoopStat({ running: false, rounds, sent, failed, reason: "手动停止" });
      try {
        await mqttCancelBatch(connId, jobId);
      } catch (e) {
        if (!token.unmounted) toastError("取消失败", e);
      }
    };

    try {
      while (!token.stop) {
        const countThisRound = Math.max(
          1,
          Math.min(pubCount, Math.ceil((cfg.totalLimit - sent) / 1))
        );
        let cur: BatchJob;
        try {
          cur = await mqttStartBatch(connId, buildBatchReq(countThisRound));
        } catch (e) {
          if (token.stop) break;
          failStreak += 1;
          const msg = errText(e);
          if (failStreak >= cfg.failLimit) {
            setLoopStat({ running: false, rounds, sent, failed, reason: `连续 ${failStreak} 轮启动失败：${msg}` });
            return;
          }
          setLoopStat({ running: true, rounds, sent, failed, reason: `本轮启动失败（${msg}），${cfg.intervalSec}s 后重试` });
          await sleep(cfg.intervalSec * 1000, ac.signal);
          continue;
        }
        if (token.stop) {
          // 启动请求返回前用户已点停止：取消刚创建的任务，不再等终态
          if (!token.unmounted) await stopNow(cur.id);
          return;
        }
        setBatchJob(cur);
        try {
          cur = await awaitBatchTerminal("mqtt", connId, cur.id, setBatchJob, {
            job: cur,
            signal: ac.signal,
          });
        } catch (e) {
          if (e instanceof BatchWaitError && e.code === "aborted") {
            if (!token.unmounted) await stopNow(cur.id);
            return;
          }
          if (token.stop) {
            // 停止与断流同时发生：仍要取消这一轮，别把任务留在后台
            if (!token.unmounted) await stopNow(cur.id);
            return;
          }
          // 超时/进度流中断只代表"没等到终态"，任务可能仍在后台执行，不累计失败轮次
          toastError("等待批量任务结束失败", e);
          setLoopStat({ running: false, rounds, sent, failed, reason: errText(e) });
          return;
        }
        if (token.stop) {
          if (!token.unmounted) await stopNow(cur.id);
          return;
        }
        rounds += 1;
        sent += cur.sent;
        failed += cur.failed;
        failStreak =
          cur.status === "error" || (cur.total > 0 && cur.failed >= cur.total)
            ? failStreak + 1
            : 0;

        let reason = "";
        if (sent >= cfg.totalLimit) reason = `达到总量上限 ${cfg.totalLimit} 条`;
        else if (cfg.maxRounds > 0 && rounds >= cfg.maxRounds) reason = `达到轮次上限 ${cfg.maxRounds} 轮`;
        else if (failStreak >= cfg.failLimit) reason = "连续轮次投递失败";

        if (reason) {
          setLoopStat({ running: false, rounds, sent, failed, reason });
          message.info(`循环发送结束：${reason}`);
          return;
        }
        setLoopStat({ running: true, rounds, sent, failed, reason: `下一轮将在 ${cfg.intervalSec}s 后开始` });

        await sleep(cfg.intervalSec * 1000, ac.signal);
      }
      if (!token.unmounted) {
        setLoopStat((s) => ({ ...s, running: false, reason: "手动停止" }));
      }
    } catch (e) {
      // 兜底：任何意外异常都要释放 running，并让用户看到原因
      if (!token.unmounted) {
        toastError("循环发送异常", e);
        setLoopStat({ running: false, rounds, sent, failed, reason: errText(e) });
      }
    } finally {
      // 只由"仍是当前循环"的实例收尾：旧循环取消期间用户已开始新循环时，不能把新循环的 running 关掉
      if (loopToken.current === token) {
        loopToken.current = null;
        if (!token.unmounted) {
          setLoopStat((s) =>
            s.running ? { ...s, running: false, reason: s.reason || "循环已结束" } : s
          );
        }
      }
    }
  };

  return (
    <div className="flex h-full flex-col">
      <ConnBar conn={conn} />
      <div className="min-h-0 flex-1 overflow-auto p-4">
        <Tabs
          className="omni-tabs-pills"
          items={[
            {
              key: "topics",
              label: `主题（${topics.length}）`,
              children: (
                <RowTable
                  rows={topics}
                  columns={[
                    { key: "topic", label: "主题" },
                    { key: "clients_count", label: "订阅数" },
                    { key: "retained_count", label: "保留消息" },
                    { key: "messages_in", label: "流入" },
                    { key: "messages_out", label: "流出" },
                  ]}
                />
              ),
            },
            {
              key: "clients",
              label: `客户端（${clients.length}）`,
              children: (
                <RowTable
                  rows={clients}
                  columns={[
                    { key: "clientid", label: "ClientID" },
                    { key: "username", label: "用户名" },
                    { key: "ip_address", label: "IP" },
                    { key: "port", label: "端口" },
                    { key: "online", label: "在线", bool: true },
                  ]}
                />
              ),
            },
            {
              key: "subs",
              label: `订阅（${subs.length}）`,
              children: (
                <RowTable
                  rows={subs}
                  columns={[
                    { key: "clientid", label: "ClientID" },
                    { key: "topic", label: "订阅主题" },
                    { key: "qos", label: "QoS" },
                  ]}
                />
              ),
            },
            {
              key: "publish",
              label: "发布消息",
              children: (
                <div className="max-w-3xl space-y-3">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="text-xs font-medium text-content">发布消息</span>
                    <span className="text-[11px] text-content-faint">向 MQTT 主题发布消息，QoS 与 retain 可选</span>
                  </div>

                  <div className="max-w-3xl space-y-2.5 rounded-lg border border-line-subtle bg-surface-panel p-3">
                    <div className="grid grid-cols-1 gap-2.5 md:grid-cols-[minmax(0,1fr)_240px]">
                      <div>
                        <div className="mb-1 flex items-center gap-2 text-xs text-content-muted">
                          主题 <span className="text-danger">*</span>
                        </div>
                        <Input
                          value={pubTopic}
                          onChange={(e) => setPubTopic(e.target.value)}
                          placeholder="如 sensor/temp/1"
                          className="font-mono"
                        />
                      </div>
                      <div>
                        <div className="mb-1 text-xs text-content-muted">QoS</div>
                        <Select
                          value={pubQos}
                          onChange={(v) => setPubQos(v)}
                          style={{ width: "100%" }}
                          options={[
                            { value: 0, label: "QoS 0" },
                            { value: 1, label: "QoS 1" },
                            { value: 2, label: "QoS 2" },
                          ]}
                        />
                      </div>
                    </div>

                    <div
                      onKeyDown={(e) => {
                        if ((e.ctrlKey || e.metaKey) && e.key === "Enter") {
                          e.preventDefault();
                          if (pubAdvOpen) {
                            if (batchJob?.status === "running") return;
                            runBatch();
                          } else {
                            publish();
                          }
                        }
                      }}
                    >
                      <div className="mb-1 flex items-center gap-2 text-xs text-content-muted">
                        消息内容 <span className="text-danger">*</span>
                        <span className="ml-auto text-[10px] text-content-faint">
                          {pubPayload.length} 字符 · Ctrl+Enter {pubAdvOpen ? "投递" : "发布"}
                        </span>
                      </div>
                      <Input.TextArea
                        value={pubPayload}
                        onChange={(e) => setPubPayload(e.target.value)}
                        onKeyDown={(e) => {
                          if ((e.ctrlKey || e.metaKey) && e.key === "Enter") {
                            e.preventDefault();
                            if (pubAdvOpen) {
                              if (batchJob?.status === "running") return;
                              runBatch();
                            } else {
                              publish();
                            }
                          }
                        }}
                        placeholder={'{"event":"test","ts":1700000000}'}
                        autoSize={{ minRows: 8, maxRows: 18 }}
                        className="font-mono"
                      />
                      {pubAdvOpen && (
                        <div className="mt-1 text-[10px] text-content-faint">
                          批量投递时这条内容作为模板，可用{" "}
                          {"{{seq}} {{uuid}} {{ts}} {{target}}"} 占位符；留空将投递空内容
                        </div>
                      )}
                    </div>

                    <div className="flex items-center gap-4">
                      <Checkbox checked={pubRetain} onChange={(e) => setPubRetain(e.target.checked)}>
                        保留消息（retain）
                      </Checkbox>
                    </div>

                    <div className="relative flex items-center justify-center py-1">
                      <div className="absolute inset-x-0 top-1/2 h-px bg-line-subtle" />
                      <button
                        type="button"
                        title="高级设置"
                        onClick={() => setPubAdvOpen((o) => !o)}
                        className={`relative z-10 flex cursor-pointer items-center gap-1 rounded-full border bg-surface-panel px-2.5 py-[3px] text-[11px] shadow-sm transition-colors ${
                          pubAdvOpen
                            ? "border-primary/40 text-primary"
                            : "border-line text-content-muted hover:border-primary/40 hover:text-primary"
                        }`}
                      >
                        高级设置
                        <ChevronDown className={`h-3 w-3 transition-transform ${pubAdvOpen ? "rotate-180" : ""}`} />
                      </button>
                    </div>

                    {pubAdvOpen && (
                      <div className="space-y-2.5 rounded border border-line-subtle bg-surface-raised p-2">
                        <div className="grid grid-cols-2 gap-2">
                          <div>
                            <div className="mb-1 text-xs text-content-muted">投递条数</div>
                            <InputNumber
                              min={1}
                              max={5000}
                              value={pubCount}
                              onChange={(v) => setPubCount(v ?? 1)}
                              style={{ width: "100%" }}
                            />
                          </div>
                          <div>
                            <div className="mb-1 text-xs text-content-muted">速率（条/秒，0 不限）</div>
                            <InputNumber
                              min={0}
                              max={5000}
                              value={pubRate}
                              onChange={(v) => setPubRate(v ?? 0)}
                              style={{ width: "100%" }}
                            />
                          </div>
                        </div>

                        {/* 循环发送：定时器在前端，关页面即停；开关只决定下方主按钮走不走循环 */}
                        <div className="rounded border border-line-subtle">
                          <div className="flex items-center gap-1.5 px-2 pb-0.5 pt-1.5 text-[11px] text-content-muted">
                            <label className="flex cursor-pointer items-center gap-1.5">
                              <input
                                type="checkbox"
                                checked={loopMode}
                                disabled={loopStat.running}
                                onChange={(e) => setLoopMode(e.target.checked)}
                              />
                              循环发送
                            </label>
                            <span className="text-[10px] text-content-faint">
                              定时器在前端，关闭或刷新本页即停
                            </span>
                          </div>
                          <div className="grid grid-cols-2 gap-2 px-2 pt-1">
                            <div>
                              <div className="mb-1 text-[10px] text-content-faint">间隔（秒）</div>
                              <InputNumber
                                min={1}
                                max={3600}
                                value={loopCfg.intervalSec}
                                disabled={loopStat.running}
                                onChange={(v) => setLoopCfg({ ...loopCfg, intervalSec: v ?? 5 })}
                                style={{ width: "100%" }}
                              />
                            </div>
                            <div>
                              <div className="mb-1 text-[10px] text-content-faint">总量上限（条）</div>
                              <InputNumber
                                min={1}
                                max={2000000}
                                value={loopCfg.totalLimit}
                                disabled={loopStat.running}
                                onChange={(v) => setLoopCfg({ ...loopCfg, totalLimit: v ?? 1000 })}
                                style={{ width: "100%" }}
                              />
                            </div>
                            <div>
                              <div className="mb-1 text-[10px] text-content-faint">最大轮次（0 不限）</div>
                              <InputNumber
                                min={0}
                                max={100000}
                                value={loopCfg.maxRounds}
                                disabled={loopStat.running}
                                onChange={(v) => setLoopCfg({ ...loopCfg, maxRounds: v ?? 0 })}
                                style={{ width: "100%" }}
                              />
                            </div>
                            <div>
                              <div className="mb-1 text-[10px] text-content-faint">连续失败即止</div>
                              <InputNumber
                                min={1}
                                max={100}
                                value={loopCfg.failLimit}
                                disabled={loopStat.running}
                                onChange={(v) => setLoopCfg({ ...loopCfg, failLimit: v ?? 5 })}
                                style={{ width: "100%" }}
                              />
                            </div>
                          </div>
                          <div className="flex flex-wrap items-center gap-2 px-2 pb-2 pt-1.5">
                            {loopStat.rounds > 0 || loopStat.running || loopStat.reason ? (
                              <span className="text-[10px] text-content-muted">
                                第 {loopStat.rounds} 轮 ｜ 已发 {loopStat.sent} 条
                                {loopStat.failed > 0 && (
                                  <span className="text-danger">（失败 {loopStat.failed}）</span>
                                )}
                                {loopStat.reason && (
                                  <span className="text-content-faint"> ｜ {loopStat.reason}</span>
                                )}
                              </span>
                            ) : (
                              <span className="text-[10px] text-content-faint">
                                每轮按上方参数发一次，达到任一条件即停止
                              </span>
                            )}
                          </div>
                        </div>
                      </div>
                    )}

                    <div className="flex flex-wrap items-center gap-2 pt-0.5">
                      {pubAdvOpen ? (
                        <>
                          {loopStat.running ? (
                            <Button variant="outlined" danger onClick={stopLoop}>
                              停止循环
                            </Button>
                          ) : batchJob?.status === "running" ? (
                            <Button
                              variant="outlined"
                              danger
                              onClick={() =>
                                mqttCancelBatch(connId, batchJob.id).catch((e) =>
                                  toastError("取消失败", e)
                                )
                              }
                            >
                              取消
                            </Button>
                          ) : (
                            <Button
                              type="primary"
                              icon={loopMode ? <RotateCcw className="h-4 w-4" /> : <Send className="h-4 w-4" />}
                              loading={batchStarting}
                              disabled={!pubTopic.trim() || !pubPayload.trim()}
                              onClick={loopMode ? runLoop : runBatch}
                            >
                              {loopMode ? "开始循环投递" : "批量投递"}
                            </Button>
                          )}
                        </>
                      ) : (
                        <Button
                          type="primary"
                          icon={<Send className="h-4 w-4" />}
                          onClick={publish}
                          disabled={!pubTopic.trim() || !pubPayload.trim()}
                        >
                          发布
                        </Button>
                      )}
                      <Button
                        variant="outlined"
                        disabled={!pubTopic && !pubPayload}
                        onClick={() => {
                          setPubTopic("");
                          setPubPayload("");
                          setPubCount(1);
                          setPubRate(0);
                          setLoopMode(false);
                        }}
                      >
                        清空
                      </Button>
                      <span className="ml-auto text-[11px] text-content-faint">
                        {!pubTopic.trim() || !pubPayload.trim()
                          ? "先填写主题与消息内容"
                          : batchJob?.status === "running"
                            ? `投递中：已发 ${batchJob.sent} / ${batchJob.total} 条`
                            : pubAdvOpen
                              ? loopMode
                                ? `每轮 ${pubCount} 条，间隔 ${loopCfg.intervalSec}s，上限 ${loopCfg.totalLimit} 条${loopCfg.maxRounds > 0 ? ` / ${loopCfg.maxRounds} 轮` : ""}`
                                : `将投递 ${pubCount} 条（单次上限 5000 条）`
                              : "将发布 1 条消息"}
                      </span>
                    </div>
                  </div>
                </div>
              ),
            },
          ]}
        />
      </div>
    </div>
  );
}

function RowTable({
  rows,
  columns,
}: {
  rows: Row[];
  columns: { key: string; label: string; bool?: boolean }[];
}) {
  if (rows.length === 0) {
    return <div className="py-8 text-center text-sm text-content-faint">暂无数据</div>;
  }
  return (
    <div className="overflow-hidden rounded-lg border border-line">
      <div className="flex border-b border-line bg-surface-panel">
        {columns.map((c) => (
          <div key={c.key} className="flex-1 px-3 py-2 text-xs font-medium text-content-secondary">
            {c.label}
          </div>
        ))}
      </div>
      {rows.map((r, i) => (
        <div key={i} className="flex border-b border-line-subtle last:border-0 hover:bg-black/5">
          {columns.map((c) => {
            const v = r[c.key];
            if (c.bool) {
              return (
                <div key={c.key} className="flex-1 px-3 py-1.5">
                  <Tag color={v === true ? "green" : "default"}>{v === true ? "是" : "否"}</Tag>
                </div>
              );
            }
            return (
              <div key={c.key} className="flex-1 truncate px-3 py-1.5 font-mono text-sm text-content">
                {String(v ?? "")}
              </div>
            );
          })}
        </div>
      ))}
    </div>
  );
}
