import { toastError } from "../../lib/toast";
import { useEffect, useState } from "react";
import { useParams } from "react-router-dom";
import { Send } from "lucide-react";
import { App, Button, Checkbox, Input, Select, Tabs, Tag } from "antd";
import { useConnectionStore } from "../../stores/connectionStore";
import ConnBar from "../../components/ui/ConnBar";
import { mqttClients, mqttSubscriptions, mqttTopics, mqttPublish } from "../../api/mqtt";

type Row = Record<string, unknown>;

export default function MQTTPage() {
  const { message } = App.useApp();
  const { connId } = useParams<{ connId: string }>();
  const conn = useConnectionStore((s) => s.connections.find((c) => c.id === connId));
  const [topics, setTopics] = useState<Row[]>([]);
  const [clients, setClients] = useState<Row[]>([]);
  const [subs, setSubs] = useState<Row[]>([]);
  const [pubTopic, setPubTopic] = useState("");
  const [pubPayload, setPubPayload] = useState("");
  const [pubQos, setPubQos] = useState(0);
  const [pubRetain, setPubRetain] = useState(false);

  useEffect(() => {
    if (!connId) return;
    mqttTopics(connId).then(setTopics).catch((e) => toastError(e));
    mqttClients(connId).then(setClients).catch((e) => toastError(e));
    mqttSubscriptions(connId).then(setSubs).catch((e) => toastError(e));
  }, [connId]);

  if (!connId || !conn) {
    return <div className="p-8 text-sm text-content-muted">连接不存在或未配置</div>;
  }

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
                <div className="max-w-xl space-y-3">
                  <Input
                    value={pubTopic}
                    onChange={(e) => setPubTopic(e.target.value)}
                    placeholder="主题"
                  />
                  <Input.TextArea
                    value={pubPayload}
                    onChange={(e) => setPubPayload(e.target.value)}
                    placeholder="消息内容"
                    autoSize={{ minRows: 4, maxRows: 12 }}
                  />
                  <div className="flex items-center gap-4">
                    <Select
                      value={pubQos}
                      onChange={(v) => setPubQos(v)}
                      style={{ width: 120 }}
                      options={[
                        { value: 0, label: "QoS 0" },
                        { value: 1, label: "QoS 1" },
                        { value: 2, label: "QoS 2" },
                      ]}
                    />
                    <Checkbox checked={pubRetain} onChange={(e) => setPubRetain(e.target.checked)}>
                      保留消息（retain）
                    </Checkbox>
                  </div>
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
