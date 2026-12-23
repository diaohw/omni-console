import { toastError } from "../../lib/toast";
import { useEffect, useState } from "react";
import type { ReactNode } from "react";
import { useNavigate } from "react-router-dom";
import type { LucideIcon } from "lucide-react";
import {
  Database,
  Terminal,
  Server,
  Search,
  MessageSquare,
  FolderTree,
  Boxes,
  Folder,
  ChevronRight,
  ChevronDown,
  Plus,
  FolderPlus,
  Pencil,
  Trash2,
  Play,
  FilePlus,
  RefreshCw,
  FolderInput,
} from "lucide-react";
import { App, Dropdown, Input, Modal, TreeSelect } from "antd";
import { useConnectionStore } from "../../stores/connectionStore";
import {
  useDeleteConnection,
  useRefreshConnections,
  useUpdateConnection,
} from "../../hooks/useConnections";
import {
  createGroup,
  deleteGroup,
  listGroups,
  updateGroup,
} from "../../api/groups";
import type { ConnConfig, GroupInfo } from "../../types";

// 构建分组树（TreeSelect 用）
function buildGroupTree(
  groups: GroupInfo[],
  parentID = ""
): { title: string; value: string; children?: ReturnType<typeof buildGroupTree> }[] {
  return groups
    .filter((g) => (g.parentId ?? "") === parentID)
    .map((g) => {
      const kids = buildGroupTree(groups, g.id);
      const node: {
        title: string;
        value: string;
        children?: ReturnType<typeof buildGroupTree>;
      } = { title: g.name, value: g.id };
      if (kids.length) node.children = kids;
      return node;
    });
}

const TYPE_ICON: Record<string, LucideIcon> = {
  mysql: Database,
  postgresql: Database,
  clickhouse: Database,
  dm: Database,
  redis: Server,
  mongodb: Boxes,
  elasticsearch: Search,
  influxdb: Database,
  kafka: MessageSquare,
  rabbitmq: MessageSquare,
  rocketmq: MessageSquare,
  mqtt: MessageSquare,
  zookeeper: FolderTree,
  ssh: Terminal,
};

const TYPE_ROUTE: Record<string, string> = {
  mysql: "/sql",
  postgresql: "/sql",
  clickhouse: "/sql",
  dm: "/sql",
  redis: "/redis",
  mongodb: "/mongo",
  elasticsearch: "/es",
  influxdb: "/influxdb",
  kafka: "/kafka",
  rabbitmq: "/rabbitmq",
  rocketmq: "/rocketmq",
  mqtt: "/mqtt",
  zookeeper: "/zk",
  ssh: "/terminal",
};

const TYPE_LABEL: Record<string, string> = {
  mysql: "MySQL",
  postgresql: "PostgreSQL",
  clickhouse: "ClickHouse",
  dm: "达梦 DM",
  redis: "Redis",
  mongodb: "MongoDB",
  elasticsearch: "Elasticsearch",
  influxdb: "InfluxDB",
  kafka: "Kafka",
  rabbitmq: "RabbitMQ",
  rocketmq: "RocketMQ",
  mqtt: "MQTT",
  zookeeper: "Zookeeper",
  ssh: "SSH",
};

export default function ConnectionTree() {
  const { message, modal } = App.useApp();
  const connections = useConnectionStore((s) => s.connections);
  const refreshConnections = useRefreshConnections();
  const deleteConn = useDeleteConnection();
  const updateConn = useUpdateConnection();
  const navigate = useNavigate();

  // 移动连接到其他分组
  const [moveTarget, setMoveTarget] = useState<ConnConfig | null>(null);
  const [moveGroupId, setMoveGroupId] = useState<string>("default");
  const [moving, setMoving] = useState(false);
  const [expanded, setExpanded] = useState<Record<string, boolean>>({});
  const [groups, setGroups] = useState<GroupInfo[]>([]);

  // 分组弹窗（新建 / 重命名）
  const [groupModal, setGroupModal] = useState<{
    open: boolean;
    parentId: string;
    editId?: string;
    name: string;
  }>({ open: false, parentId: "", name: "" });
  const [saving, setSaving] = useState(false);

  const reloadGroups = () =>
    listGroups()
      .then(setGroups)
      .catch((e) => toastError("加载分组失败", e));

  useEffect(() => {
    reloadGroups();
  }, []);

  const toggle = (id: string) => setExpanded((s) => ({ ...s, [id]: !s[id] }));

  const openCreate = (parentId: string) =>
    setGroupModal({ open: true, parentId, name: "" });

  const openRename = (g: GroupInfo) =>
    setGroupModal({
      open: true,
      parentId: g.parentId ?? "",
      editId: g.id,
      name: g.name,
    });

  const closeModal = () =>
    setGroupModal({ open: false, parentId: "", name: "" });

  const submitGroup = () => {
    const name = groupModal.name.trim();
    if (!name) {
      message.warning("请输入分组名称");
      return;
    }
    setSaving(true);
    const action = groupModal.editId
      ? updateGroup(groupModal.editId, name)
      : createGroup(name, groupModal.parentId);
    action
      .then(() => {
        message.success(groupModal.editId ? "已重命名" : "分组已创建");
        if (groupModal.parentId) {
          setExpanded((s) => ({ ...s, [groupModal.parentId]: true }));
        }
        closeModal();
        reloadGroups();
      })
      .catch((e) => {
        toastError(e);
        message.error(groupModal.editId ? "重命名失败" : "创建失败");
      })
      .finally(() => setSaving(false));
  };

  const confirmDelete = (g: GroupInfo) => {
    if (g.id === "default") {
      message.warning("默认分组不可删除");
      return;
    }
    modal.confirm({
      title: `删除分组「${g.name}」`,
      content: "确认删除该分组？若分组下仍有子分组或连接，将无法删除。",
      okText: "删除",
      okButtonProps: { danger: true },
      onOk: () =>
        deleteGroup(g.id)
          .then(() => {
            message.success("已删除");
            reloadGroups();
          })
          .catch((e) => {
            toastError(e);
            message.error(e?.response?.data?.error || "删除失败");
          }),
    });
  };

  // 重新加载连接列表（走查询层失效重取）
  const reloadConnections = () => {
    void refreshConnections();
  };

  const openConn = (c: ConnConfig) =>
    navigate(`${TYPE_ROUTE[c.type] ?? "/connections"}/${c.id}`);

  const confirmDeleteConn = (c: ConnConfig) => {
    modal.confirm({
      title: `删除连接「${c.name}」`,
      content: "确认删除该连接？此操作不可恢复。",
      okText: "删除",
      okButtonProps: { danger: true },
      onOk: () =>
        deleteConn
          .mutateAsync(c.id)
          .then(() => {
            message.success("已删除");
          })
          .catch((e) => {
            toastError(e);
            message.error(e?.response?.data?.error || "删除失败");
          }),
    });
  };

  const openMove = (c: ConnConfig) => {
    setMoveGroupId(c.groupId ?? "default");
    setMoveTarget(c);
  };

  const submitMove = () => {
    if (!moveTarget) return;
    const g = groups.find((x) => x.id === moveGroupId);
    const payload: ConnConfig = {
      ...moveTarget,
      groupId: moveGroupId,
      group: g?.name ?? "",
    };
    setMoving(true);
    updateConn
      .mutateAsync(payload)
      .then(() => {
        message.success(`已移动到「${g?.name ?? "分组"}」`);
        setMoveTarget(null);
      })
      .catch((e) => {
        toastError(e);
        message.error(e?.response?.data?.error || "移动失败");
      })
      .finally(() => setMoving(false));
  };

  // 递归渲染分组树（parentID 为空 = 根级）
  const renderGroups = (parentID: string, depth: number): ReactNode => {
    const children = groups.filter((g) => (g.parentId ?? "") === parentID);
    const conns = connections.filter((c) => (c.groupId ?? "default") === parentID);

    return (
      <>
        {children.map((g) => {
          const open = expanded[g.id] !== false;
          return (
            <div key={g.id}>
              {/* 阻止冒泡到树区容器，避免同时弹「新建组」菜单 */}
              <div onContextMenu={(e) => e.stopPropagation()}>
                <Dropdown
                  trigger={["contextMenu"]}
                  menu={{
                    items: [
                      {
                        key: "add",
                        label: "新建子分组",
                        icon: <FolderPlus className="h-3.5 w-3.5" />,
                      },
                      {
                        key: "rename",
                        label: "重命名",
                        icon: <Pencil className="h-3.5 w-3.5" />,
                      },
                      { type: "divider" },
                      {
                        key: "delete",
                        label: "删除分组",
                        danger: true,
                        icon: <Trash2 className="h-3.5 w-3.5" />,
                      },
                    ],
                    onClick: ({ key, domEvent }) => {
                      domEvent.stopPropagation();
                      if (key === "add") openCreate(g.id);
                      else if (key === "rename") openRename(g);
                      else if (key === "delete") confirmDelete(g);
                    },
                  }}
                >
                  <button
                    type="button"
                    onClick={() => toggle(g.id)}
                    className="flex w-full cursor-pointer items-center gap-1 rounded-md py-1.5 pr-2 text-sm text-content-secondary transition-colors hover:bg-surface-raised hover:text-content"
                    style={{ paddingLeft: depth * 12 + 8 }}
                  >
                    {open ? (
                      <ChevronDown className="h-3.5 w-3.5 shrink-0 text-content-muted" />
                    ) : (
                      <ChevronRight className="h-3.5 w-3.5 shrink-0 text-content-muted" />
                    )}
                    <Folder className="h-4 w-4 shrink-0 text-primary-light" />
                    <span className="truncate">{g.name}</span>
                  </button>
                </Dropdown>
              </div>
              {open && renderGroups(g.id, depth + 1)}
            </div>
          );
        })}

        {conns.map((c) => {
          const Icon = TYPE_ICON[c.type] ?? Server;
          const isDb = ["mysql", "postgresql", "clickhouse", "dm"].includes(c.type);
          return (
            <div key={c.id} onContextMenu={(e) => e.stopPropagation()}>
              <Dropdown
                trigger={["contextMenu"]}
                menu={{
                  items: [
                    {
                      key: "open",
                      label: "打开",
                      icon: <Play className="h-3.5 w-3.5" />,
                    },
                    ...(isDb
                      ? [
                          {
                            key: "query",
                            label: "新建查询",
                            icon: <FilePlus className="h-3.5 w-3.5" />,
                          },
                        ]
                      : []),
                    {
                      key: "refresh",
                      label: "刷新重载",
                      icon: <RefreshCw className="h-3.5 w-3.5" />,
                    },
                    {
                      key: "move",
                      label: "移动到分组",
                      icon: <FolderInput className="h-3.5 w-3.5" />,
                    },
                    { type: "divider" as const },
                    {
                      key: "edit",
                      label: "编辑",
                      icon: <Pencil className="h-3.5 w-3.5" />,
                    },
                    {
                      key: "delete",
                      label: "删除",
                      danger: true,
                      icon: <Trash2 className="h-3.5 w-3.5" />,
                    },
                  ],
                  onClick: ({ key, domEvent }) => {
                    domEvent.stopPropagation();
                    if (key === "open" || key === "query") openConn(c);
                    else if (key === "refresh") reloadConnections();
                    else if (key === "move") openMove(c);
                    else if (key === "edit") navigate(`/connections/${c.id}/edit`);
                    else if (key === "delete") confirmDeleteConn(c);
                  },
                }}
              >
                <button
                  type="button"
                  onClick={() => openConn(c)}
                  className="flex w-full cursor-pointer items-center gap-2 rounded-md py-1.5 pr-2 text-sm text-content transition-colors hover:bg-surface-raised hover:text-content"
                  style={{ paddingLeft: depth * 12 + 20 }}
                  title={`${TYPE_LABEL[c.type] ?? c.type} · ${c.host}:${c.port}`}
                >
                  <Icon className="h-4 w-4 shrink-0 text-primary-light" />
                  <span className="truncate">{c.name}</span>
                </button>
              </Dropdown>
            </div>
          );
        })}
      </>
    );
  };

  return (
    <div className="flex h-full flex-col">
      {/* 头部：标题 + 新建菜单 */}
      <div className="flex items-center justify-between px-3 py-3">
        <span className="text-xs font-semibold uppercase tracking-wider text-content-muted">
          连接
        </span>
        <Dropdown
          trigger={["click"]}
          placement="bottomRight"
          menu={{
            items: [
              { key: "conn", label: "新建连接", icon: <Plus className="h-3.5 w-3.5" /> },
              {
                key: "group",
                label: "新建分组",
                icon: <FolderPlus className="h-3.5 w-3.5" />,
              },
            ],
            onClick: ({ key }) => {
              if (key === "conn") navigate("/connections");
              else openCreate("");
            },
          }}
        >
          <button
            type="button"
            className="flex h-6 w-6 cursor-pointer items-center justify-center rounded-md text-content-secondary transition-colors hover:bg-surface-raised hover:text-content"
            aria-label="新建"
            title="新建连接 / 分组"
          >
            <Plus className="h-4 w-4" />
          </button>
        </Dropdown>
      </div>

      {/* 树区（空白处右键也可新建根分组） */}
      <div className="flex-1 overflow-auto px-2 pb-4">
        {connections.length === 0 && groups.length === 0 ? (
          <p className="px-2 py-6 text-center text-sm text-content-faint">
            暂无连接，点击右上角 + 新建
          </p>
        ) : (
          <Dropdown
            trigger={["contextMenu"]}
            menu={{
              items: [
                {
                  key: "root",
                  label: "新建组",
                  icon: <FolderPlus className="h-3.5 w-3.5" />,
                },
              ],
              onClick: () => openCreate(""),
            }}
          >
            <div className="min-h-full">{renderGroups("", 0)}</div>
          </Dropdown>
        )}
      </div>

      <div className="border-t border-line px-3 py-2 text-xs text-content-faint">
        {connections.length} 个连接 · {groups.length} 个分组
      </div>

      {/* 新建 / 重命名分组弹窗 */}
      <Modal
        open={groupModal.open}
        title={groupModal.editId ? "重命名分组" : "新建分组"}
        onCancel={closeModal}
        onOk={submitGroup}
        okText={groupModal.editId ? "保存" : "创建"}
        confirmLoading={saving}
        destroyOnHidden
      >
        <div className="space-y-3 pt-2">
          <div>
            <label className="mb-1.5 block text-sm text-content-secondary">
              分组名称
            </label>
            <Input
              value={groupModal.name}
              placeholder="如：生产环境"
              onChange={(e) =>
                setGroupModal((s) => ({ ...s, name: e.target.value }))
              }
              onPressEnter={submitGroup}
            />
          </div>
          <p className="text-xs text-content-faint">
            {groupModal.editId
              ? "仅修改名称，层级不变。"
              : groupModal.parentId
                ? `将创建在「${
                    groups.find((x) => x.id === groupModal.parentId)?.name ?? "分组"
                  }」下`
                : "将创建在根级"}
          </p>
        </div>
      </Modal>

      {/* 移动连接到分组 */}
      <Modal
        open={!!moveTarget}
        title={`移动连接「${moveTarget?.name ?? ""}」`}
        onCancel={() => setMoveTarget(null)}
        onOk={submitMove}
        okText="移动"
        confirmLoading={moving}
        destroyOnHidden
      >
        <div className="space-y-3 pt-2">
          <div>
            <label className="mb-1.5 block text-sm text-content-secondary">
              目标分组
            </label>
            <TreeSelect
              value={moveGroupId}
              treeData={buildGroupTree(groups)}
              treeDefaultExpandAll
              onChange={(v) => setMoveGroupId(v as string)}
              style={{ width: "100%" }}
            />
          </div>
          <p className="text-xs text-content-faint">
            当前分组：
            {groups.find((x) => x.id === (moveTarget?.groupId ?? "default"))?.name ??
              "默认分组"}
          </p>
        </div>
      </Modal>
    </div>
  );
}
