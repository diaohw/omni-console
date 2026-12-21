import { toastError } from "../../lib/toast";
import { isOfflineError } from "../../lib/offline";
import ConnOffline from "../../components/ui/ConnOffline";
import { useEffect, useState } from "react";
import { useParams } from "react-router-dom";
import { FolderTree, FileText, ChevronRight, ChevronDown, Plus, Trash2, Save } from "lucide-react";
import { App, Button, Input, Modal, Tag } from "antd";
import { useConnectionStore } from "../../stores/connectionStore";
import ConnBar from "../../components/ui/ConnBar";
import { ResizableAside } from "../../components/layout/WorkspaceSplit";
import { listChildren, getNode, createNode, setNodeData, deleteNode } from "../../api/zk";
import type { ZkNode } from "../../api/zk";

export default function ZookeeperPage() {
  const { message } = App.useApp();
  const { connId } = useParams<{ connId: string }>();
  const conn = useConnectionStore((s) => s.connections.find((c) => c.id === connId));
  const [selected, setSelected] = useState("");
  const [node, setNode] = useState<ZkNode | null>(null);
  const [editing, setEditing] = useState(false);
  const [editData, setEditData] = useState("");
  const [createVisible, setCreateVisible] = useState(false);
  const [createName, setCreateName] = useState("");
  /** 目标服务不可达：内容区直接显示离线空态，不展开原因 */
  const [offline, setOffline] = useState(false);

  const reloadAll = () => {
    if (!connId) return;
    listChildren(connId, "/").catch((e) => {
      if (isOfflineError(e)) setOffline(true);
    });
  };

  useEffect(() => {
    setOffline(false);
    reloadAll();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [connId]);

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

  const select = (path: string) => {
    setSelected(path);
    setEditing(false);
    getNode(connId, path)
      .then((n) => {
        setNode(n);
        setEditData(n.data);
      })
      .catch((e) => toastError("加载节点失败", e));
  };

  const saveData = () => {
    if (!selected) return;
    setNodeData(connId, selected, editData)
      .then(() => {
        message.success("数据已保存");
        setEditing(false);
        select(selected);
      })
      .catch((e) => {
        toastError("保存失败", e);
      });
  };

  const removeNode = () => {
    if (!selected) return;
    deleteNode(connId, selected)
      .then(() => {
        message.success("节点已删除");
        setSelected("");
        setNode(null);
      })
      .catch((e) => {
        toastError("删除失败（可能有子节点）", e);
      });
  };

  const doCreate = () => {
    if (!selected || !createName.trim()) return;
    const child = selected === "/" ? `/${createName.trim()}` : `${selected}/${createName.trim()}`;
    createNode(connId, child, "")
      .then(() => {
        message.success("节点已创建");
        setCreateVisible(false);
        setCreateName("");
      })
      .catch((e) => {
        toastError("创建失败", e);
      });
  };

  return (
    <div className="flex h-full flex-col">
      <ConnBar conn={conn} />

      <div className="flex min-h-0 flex-1">
        <ResizableAside defaultWidth={288} persistKey="omni.pane.zk" className="py-2">
          <ZkTreeNode connId={connId} path="/" name="/" depth={0} onSelect={select} />
        </ResizableAside>

        <div className="min-w-0 flex-1 overflow-auto p-4">
          {node ? (
            <div>
              <div className="mb-3 flex items-center gap-2">
                <span className="font-mono text-base font-medium text-content">{node.path}</span>
                {node.ephemeral && (
                  <Tag color="orange">临时节点</Tag>
                )}
                <div className="ml-auto flex gap-2">
                  <Button size="small" variant="outlined" icon={<Plus className="h-3.5 w-3.5" />} onClick={() => setCreateVisible(true)}>
                    新建子节点
                  </Button>
                  {editing ? (
                    <Button size="small" type="primary" icon={<Save className="h-3.5 w-3.5" />} onClick={saveData}>
                      保存
                    </Button>
                  ) : (
                    <Button size="small" variant="outlined" onClick={() => setEditing(true)}>
                      编辑数据
                    </Button>
                  )}
                  <Button size="small" danger icon={<Trash2 className="h-3.5 w-3.5" />} onClick={removeNode}>
                    删除
                  </Button>
                </div>
              </div>
              <div className="mb-4 flex gap-4 text-xs text-content-muted">
                <span>version={node.version}</span>
                <span>ctime={new Date(node.ctime).toLocaleString()}</span>
              </div>
              <div className="text-sm text-content-secondary">数据</div>
              {editing ? (
                <textarea
                  value={editData}
                  onChange={(e) => setEditData(e.target.value)}
                  className="mt-2 min-h-40 w-full resize-y rounded-lg border border-line bg-surface-panel p-4 font-mono text-sm text-content outline-none"
                />
              ) : (
                <pre className="mt-2 whitespace-pre-wrap break-all rounded-lg border border-line bg-surface-panel p-4 font-mono text-sm text-content">
                  {node.data || "(空)"}
                </pre>
              )}
            </div>
          ) : (
            <div className="flex h-full items-center justify-center text-sm text-content-faint">
              选择左侧节点查看数据
            </div>
          )}
        </div>
      </div>

      <Modal
        open={createVisible}
        title="新建子节点"
        onCancel={() => setCreateVisible(false)}
        footer={
          <div className="flex justify-end gap-2">
            <Button onClick={() => setCreateVisible(false)}>取消</Button>
            <Button type="primary" onClick={doCreate}>创建</Button>
          </div>
        }
      >
        <Input value={createName} onChange={(e) => setCreateName(e.target.value)} placeholder="子节点名称" />
      </Modal>
    </div>
  );
}

function ZkTreeNode({
  connId,
  path,
  name,
  depth,
  onSelect,
}: {
  connId: string;
  path: string;
  name: string;
  depth: number;
  onSelect: (path: string) => void;
}) {
  const [children, setChildren] = useState<string[] | null>(null);
  const [open, setOpen] = useState(false);

  const toggle = () => {
    if (!open && children === null) {
      listChildren(connId, path)
        .then(setChildren)
        .catch((e) => toastError("加载子节点失败", e));
    }
    setOpen(!open);
    onSelect(path);
  };

  const childPath = (c: string) => (path === "/" ? `/${c}` : `${path}/${c}`);

  return (
    <div>
      <button
        type="button"
        onClick={toggle}
        className="flex w-full cursor-pointer items-center gap-1.5 px-2 py-1 text-left font-mono text-sm text-content transition-colors hover:bg-surface-raised"
        style={{ paddingLeft: depth * 14 + 8 }}
      >
        {children === null || children.length > 0 ? (
          open ? (
            <ChevronDown className="h-3.5 w-3.5 shrink-0 text-content-muted" />
          ) : (
            <ChevronRight className="h-3.5 w-3.5 shrink-0 text-content-muted" />
          )
        ) : (
          <FileText className="h-3.5 w-3.5 shrink-0 text-content-faint" />
        )}
        <FolderTree className="h-3.5 w-3.5 shrink-0 text-primary-light" />
        <span className="truncate">{name}</span>
      </button>

      {open &&
        children?.map((c) => (
          <ZkTreeNode
            key={c}
            connId={connId}
            path={childPath(c)}
            name={c}
            depth={depth + 1}
            onSelect={onSelect}
          />
        ))}
    </div>
  );
}
