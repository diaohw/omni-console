import { toastError } from "../../lib/toast";
import { useEffect, useState } from "react";
import { useParams } from "react-router-dom";
import { Send } from "lucide-react";
import { App, Button, Input, Tabs, Tag } from "antd";
import { useConnectionStore } from "../../stores/connectionStore";
import ConnBar from "../../components/ui/ConnBar";
import { rmqExchanges, rmqQueues, rmqBindings, rmqGetMessages, rmqPublish } from "../../api/rabbitmq";

type Row = Record<string, unknown>;

export default function RabbitMQPage() {
  const { message } = App.useApp();
  const { connId } = useParams<{ connId: string }>();
  const conn = useConnectionStore((s) => s.connections.find((c) => c.id === connId));
  const [exchanges, setExchanges] = useState<Row[]>([]);
  const [queues, setQueues] = useState<Row[]>([]);
  const [bindings, setBindings] = useState<Row[]>([]);
  const [tab, setTab] = useState("exchanges");
  const [msgQueue, setMsgQueue] = useState("");
  const [msgList, setMsgList] = useState<Row[]>([]);
  const [pubExchange, setPubExchange] = useState("");
  const [pubRouting, setPubRouting] = useState("");
  const [pubPayload, setPubPayload] = useState("");

  useEffect(() => {
    if (!connId) return;
    rmqExchanges(connId).then(setExchanges).catch((e) => toastError(e));
    rmqQueues(connId).then(setQueues).catch((e) => toastError(e));
    rmqBindings(connId).then(setBindings).catch((e) => toastError(e));
  }, [connId]);

  if (!connId || !conn) {
    return <div className="p-8 text-sm text-content-muted">连接不存在或未配置</div>;
  }

  // 连接里配置的 VHost 作为默认虚拟主机：消息浏览/发布都落到同一个 vhost，
  // 列表也按它过滤，避免「配置里写了 /prod，工作台却显示全部 vhost」的错位。
  const vhost = (conn.database ?? "").trim();
  const scoped = (rows: Row[]) =>
    vhost ? rows.filter((r) => String(r.vhost ?? "") === vhost) : rows;
  const vhostHint = vhost ? `vhost：${vhost}` : "vhost：/（默认）";

  const browseMessages = () => {
    if (!msgQueue.trim()) {
      message.warning("请输入队列名");
      return;
    }
    rmqGetMessages(connId, vhost, msgQueue.trim(), 10)
      .then(setMsgList)
      .catch((e) => {
        toastError("获取消息失败", e);
      });
  };

  const publish = () => {
    if (!pubExchange.trim() || !pubPayload.trim()) {
      message.warning("请输入交换机与消息内容");
      return;
    }
    rmqPublish(connId, vhost, pubExchange.trim(), pubRouting, pubPayload)
      .then(() => {
        message.success("已发布");
        setPubPayload("");
      })
      .catch((e) => {
        toastError("发布失败", e);
      });
  };

  return (
    <div className="flex h-full flex-col">
      <ConnBar
        conn={conn}
        extra={
          <span className="rounded border border-line bg-surface-sunken px-1.5 py-0.5 font-mono text-[11px] text-content-muted">
            {vhostHint}
          </span>
        }
      />

      <div className="min-h-0 flex-1 overflow-auto p-4">
        <Tabs
          className="omni-tabs-pills"
          activeKey={tab}
          onChange={(v) => setTab(v)}
          items={[
            {
              key: "exchanges",
              label: `交换机（${scoped(exchanges).length}）`,
              children: (
                <RowTable
                  rows={scoped(exchanges)}
                  columns={[
                    { key: "name", label: "名称" },
                    { key: "type", label: "类型" },
                    { key: "durable", label: "持久化", bool: true },
                  ]}
                />
              ),
            },
            {
              key: "queues",
              label: `队列（${scoped(queues).length}）`,
              children: (
                <RowTable
                  rows={scoped(queues)}
                  columns={[
                    { key: "name", label: "名称" },
                    { key: "messages", label: "消息数" },
                    { key: "consumers", label: "消费者" },
                  ]}
                />
              ),
            },
            {
              key: "bindings",
              label: `绑定（${scoped(bindings).length}）`,
              children: (
                <RowTable
                  rows={scoped(bindings)}
                  columns={[
                    { key: "source", label: "源" },
                    { key: "destination", label: "目标" },
                    { key: "routing_key", label: "路由键" },
                  ]}
                />
              ),
            },
            {
              key: "messages",
              label: "消息浏览",
              children: (
                <div className="space-y-3">
                  <div className="flex items-center gap-2">
                    <Input
                      value={msgQueue}
                      onChange={(e) => setMsgQueue(e.target.value)}
                      placeholder="队列名"
                      style={{ width: 240 }}
                    />
                    <Button onClick={browseMessages}>获取消息</Button>
                  </div>
                  {msgList.length === 0 ? (
                    <div className="py-8 text-center text-sm text-content-faint">
                      输入队列名获取消息
                    </div>
                  ) : (
                    msgList.map((m, i) => (
                      <pre
                        key={i}
                        className="whitespace-pre-wrap break-all rounded-lg border border-line bg-surface-panel p-3 font-mono text-xs text-content"
                      >
                        {JSON.stringify(m, null, 2)}
                      </pre>
                    ))
                  )}
                </div>
              ),
            },
            {
              key: "publish",
              label: "发布消息",
              children: (
                <div className="max-w-xl space-y-3">
                  <Input
                    value={pubExchange}
                    onChange={(e) => setPubExchange(e.target.value)}
                    placeholder="交换机名"
                  />
                  <Input
                    value={pubRouting}
                    onChange={(e) => setPubRouting(e.target.value)}
                    placeholder="路由键（可选）"
                  />
                  <Input
                    value={pubPayload}
                    onChange={(e) => setPubPayload(e.target.value)}
                    placeholder="消息内容"
                  />
                  <Button type="primary" icon={<Send className="h-4 w-4" />} onClick={publish}>
                    发布
                  </Button>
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
