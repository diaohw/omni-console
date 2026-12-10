import { toastError } from "../../lib/toast";
import { useEffect, useState } from "react";
import { useParams } from "react-router-dom";
import { ListTree, Users, RefreshCw, Send } from "lucide-react";
import { App, Button, Input, Table } from "antd";
import { useConnectionStore } from "../../stores/connectionStore";
import ConnBar from "../../components/ui/ConnBar";
import { ResizableAside } from "../../components/layout/WorkspaceSplit";
import {
  listTopics,
  listGroups,
  listMessages,
  listPartitions,
  listGroupLags,
  produceMessage,
} from "../../api/kafka";
import type { TopicInfo, KafkaMessage, PartitionInfo, GroupLag } from "../../api/kafka";

type Tab = "messages" | "partitions" | "produce";

export default function KafkaPage() {
  const { message } = App.useApp();
  const { connId } = useParams<{ connId: string }>();
  const conn = useConnectionStore((s) => s.connections.find((c) => c.id === connId));
  const [topics, setTopics] = useState<TopicInfo[]>([]);
  const [groups, setGroups] = useState<string[]>([]);
  const [selected, setSelected] = useState("");
  const [selectedGroup, setSelectedGroup] = useState("");
  const [messages, setMessages] = useState<KafkaMessage[]>([]);
  const [partitions, setPartitions] = useState<PartitionInfo[]>([]);
  const [lags, setLags] = useState<GroupLag[]>([]);
  const [offset, setOffset] = useState(0);
  const [tab, setTab] = useState<Tab>("messages");
  const [prodKey, setProdKey] = useState("");
  const [prodValue, setProdValue] = useState("");

  const load = () => {
    if (!connId) return;
    listTopics(connId).then(setTopics).catch((e) => toastError(e));
    listGroups(connId).then(setGroups).catch((e) => toastError(e));
  };

  useEffect(load, [connId]);

  if (!connId || !conn) {
    return <div className="p-8 text-sm text-content-muted">连接不存在或未配置</div>;
  }

  const loadMessages = (topic: string, off: number) => {
    listMessages(connId, topic, off, 50)
      .then(setMessages)
      .catch((e) => toastError(e));
  };

  const selectTopic = (t: string) => {
    setSelected(t);
    setOffset(0);
    setTab("messages");
    loadMessages(t, 0);
    listPartitions(connId, t).then(setPartitions).catch((e) => toastError(e));
  };

  const selectGroup = (g: string) => {
    setSelectedGroup(g);
    listGroupLags(connId, g).then(setLags).catch((e) => toastError(e));
  };

  const prevPage = () => {
    const off = Math.max(0, offset - 50);
    setOffset(off);
    loadMessages(selected, off);
  };

  const nextPage = () => {
    const off = offset + messages.length;
    setOffset(off);
    loadMessages(selected, off);
  };

  const produce = () => {
    if (!selected || !prodValue.trim()) {
      message.warning("请输入消息内容");
      return;
    }
    produceMessage(connId, selected, prodKey, prodValue)
      .then(() => {
        message.success("消息已发送");
        setProdKey("");
        setProdValue("");
        loadMessages(selected, 0);
      })
      .catch((e) => {
        toastError("发送失败", e);
      });
  };

  return (
    <div className="flex h-full flex-col">
      <ConnBar
        conn={conn}
        extra={
          <Button size="small" icon={<RefreshCw className="h-3.5 w-3.5" />} onClick={load}>
            刷新
          </Button>
        }
      />

      <div className="flex min-h-0 flex-1">
        <ResizableAside defaultWidth={288} persistKey="omni.pane.kafka">
          <div className="flex items-center gap-1.5 px-3 py-2 text-xs text-content-muted">
            <ListTree className="h-3.5 w-3.5" /> 主题（{topics.length}）
          </div>
          {topics.map((t) => (
            <button
              key={t.name}
              type="button"
              onClick={() => selectTopic(t.name)}
              className={`flex w-full cursor-pointer items-center gap-2 px-3 py-1.5 text-left text-sm transition-colors ${
                selected === t.name ? "bg-primary/15 text-primary" : "text-content hover:bg-surface-raised"
              }`}
            >
              <span className="truncate">{t.name}</span>
              <span className="ml-auto text-xs text-content-faint">{t.partitions} 分区</span>
            </button>
          ))}

          <div className="mt-4 flex items-center gap-1.5 border-t border-line px-3 py-2 text-xs text-content-muted">
            <Users className="h-3.5 w-3.5" /> 消费者组（{groups.length}）
          </div>
          {groups.map((g) => (
            <button
              key={g}
              type="button"
              onClick={() => selectGroup(g)}
              className={`block w-full cursor-pointer truncate px-3 py-1 text-left text-sm transition-colors ${
                selectedGroup === g ? "bg-primary/15 text-primary" : "text-content-secondary hover:bg-surface-raised"
              }`}
            >
              {g}
            </button>
          ))}

          {lags.length > 0 && (
            <div className="mt-2 border-t border-line px-3 py-2">
              <div className="mb-1 text-xs text-content-muted">{selectedGroup} 消费位点</div>
              {lags.map((l) => (
                <div key={l.topic + l.partition} className="flex items-center gap-2 py-0.5 font-mono text-xs text-content-secondary">
                  <span className="truncate">{l.topic}-{l.partition}</span>
                  <span className="ml-auto shrink-0">offset={l.offset}</span>
                  <span className={`shrink-0 ${l.lag > 0 ? "text-warning" : "text-success"}`}>lag={l.lag}</span>
                </div>
              ))}
            </div>
          )}
        </ResizableAside>

        <div className="flex min-w-0 flex-1 flex-col">
          {/* Tab 栏 */}
          <div className="flex items-center gap-1 border-b border-line px-3 py-1.5">
            {(["messages", "partitions", "produce"] as Tab[]).map((t) => (
              <button
                key={t}
                type="button"
                onClick={() => setTab(t)}
                className={`cursor-pointer rounded px-2 py-0.5 text-xs transition-colors ${
                  tab === t ? "bg-primary/15 text-primary" : "text-content-muted hover:bg-surface-raised"
                }`}
              >
                {t === "messages" ? "消息" : t === "partitions" ? "分区" : "生产"}
              </button>
            ))}
          </div>

          <div className="min-h-0 flex-1 overflow-auto p-3">
            {!selected && (
              <div className="flex h-full items-center justify-center text-sm text-content-faint">
                从左侧选择主题
              </div>
            )}

            {selected && tab === "messages" && (
              <div>
                <div className="mb-2 flex items-center gap-2 text-xs text-content-muted">
                  <span>主题 {selected}</span>
                  <Input value={String(offset)} onChange={(e) => setOffset(Number(e.target.value))} style={{ width: 100 }} />
                  <Button size="small" variant="outlined" onClick={() => loadMessages(selected, offset)}>定位</Button>
                  <div className="ml-auto flex gap-1">
                    <Button size="small" variant="outlined" disabled={offset === 0} onClick={prevPage}>上一页</Button>
                    <Button size="small" variant="outlined" onClick={nextPage}>下一页</Button>
                  </div>
                </div>
                {messages.map((m, i) => (
                  <div key={i} className="mb-2 rounded-lg border border-line-subtle bg-surface-panel p-3 font-mono text-xs">
                    <div className="mb-1 flex items-center gap-3 text-content-faint">
                      <span>partition={m.partition}</span>
                      <span>offset={m.offset}</span>
                      <span>{new Date(m.timestamp).toLocaleString()}</span>
                    </div>
                    {m.key && <div className="text-primary-light">key: {m.key}</div>}
                    <div className="whitespace-pre-wrap break-all text-content">{m.value}</div>
                  </div>
                ))}
              </div>
            )}

            {selected && tab === "partitions" && (
              <Table
                size="small"
                rowKey="partition"
                dataSource={partitions}
                pagination={false}
                scroll={{ x: "max-content" }}
                columns={[
                  {
                    title: "分区",
                    dataIndex: "partition",
                    width: 80,
                    align: "right",
                    sorter: (a, b) => a.partition - b.partition,
                    defaultSortOrder: "ascend",
                  },
                  { title: "Leader", dataIndex: "leader", width: 90 },
                  {
                    title: "Replicas",
                    dataIndex: "replicas",
                    render: (v: number[]) => v.join(", "),
                  },
                  { title: "ISR", dataIndex: "isr", render: (v: number[]) => v.join(", ") },
                  {
                    title: "末尾 Offset",
                    dataIndex: "endOffset",
                    align: "right",
                    width: 120,
                    sorter: (a, b) => a.endOffset - b.endOffset,
                  },
                ]}
              />
            )}

            {selected && tab === "produce" && (
              <div className="max-w-xl space-y-3">
                <div className="text-sm text-content-secondary">向主题 {selected} 发送消息</div>
                <Input value={prodKey} onChange={(e) => setProdKey(e.target.value)} placeholder="Key（可选）" />
                <Input value={prodValue} onChange={(e) => setProdValue(e.target.value)} placeholder="Value（消息内容）" />
                <Button type="primary" icon={<Send className="h-4 w-4" />} onClick={produce}>
                  发送
                </Button>
              </div>
            )}
          </div>
        </div>
      </div>
    </div>
  );
}
