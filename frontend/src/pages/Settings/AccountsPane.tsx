import { useEffect, useState } from "react";
import { useNavigate } from "react-router-dom";
import { App, Button, Input, Modal, Select, Table, Tag } from "antd";
import type { ColumnsType } from "antd/es/table";
import { KeyRound, Plus, ShieldCheck, Trash2, UserRound } from "lucide-react";
import {
  changePassword,
  createUser,
  deleteUser,
  listUsers,
  resetPassword,
  updateUserRole,
} from "../../api/auth";
import type { AuthUser } from "../../api/auth";
import { useAuthStore } from "../../stores/authStore";

const roleLabel = (r: string) => (r === "admin" ? "管理员" : "普通用户");

export default function AccountsPane() {
  const { message, modal } = App.useApp();
  const navigate = useNavigate();
  const user = useAuthStore((s) => s.user);
  const refresh = useAuthStore((s) => s.refresh);
  const setUser = useAuthStore((s) => s.setUser);
  const clearAuth = useAuthStore((s) => s.clear);

  const isAdmin = user?.role === "admin";

  const [users, setUsers] = useState<AuthUser[]>([]);
  const [loading, setLoading] = useState(false);

  // 新增用户
  const [createOpen, setCreateOpen] = useState(false);
  const [newName, setNewName] = useState("");
  const [newPass, setNewPass] = useState("");
  const [newRole, setNewRole] = useState("user");
  const [saving, setSaving] = useState(false);

  // 重置他人密码
  const [resetTarget, setResetTarget] = useState<string | null>(null);
  const [resetPass, setResetPass] = useState("");

  // 修改自己的密码
  const [selfOpen, setSelfOpen] = useState(false);
  const [oldPass, setOldPass] = useState("");
  const [selfPass, setSelfPass] = useState("");
  const [selfPass2, setSelfPass2] = useState("");

  const load = () => {
    if (!isAdmin) return;
    setLoading(true);
    listUsers()
      .then(setUsers)
      .catch((e) => message.error(e?.response?.data?.error || "读取账号列表失败"))
      .finally(() => setLoading(false));
  };

  useEffect(() => {
    if (!user) void refresh();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    load();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [isAdmin]);

  const submitCreate = () => {
    const name = newName.trim();
    if (!name) return message.warning("请输入用户名");
    if (newPass.length < 8) return message.warning("密码至少 8 位，且不能是纯数字或常见弱口令");
    setSaving(true);
    createUser(name, newPass, newRole)
      .then(() => {
        message.success(`已创建账号 ${name}`);
        setCreateOpen(false);
        setNewName("");
        setNewPass("");
        setNewRole("user");
        load();
      })
      .catch((e) => message.error(e?.response?.data?.error || "创建失败"))
      .finally(() => setSaving(false));
  };

  const submitReset = () => {
    if (!resetTarget) return;
    if (resetPass.length < 8) return message.warning("密码至少 8 位，且不能是纯数字或常见弱口令");
    resetPassword(resetTarget, resetPass)
      .then(() => {
        message.success(`已重置 ${resetTarget} 的密码`);
        setResetTarget(null);
        setResetPass("");
      })
      .catch((e) => message.error(e?.response?.data?.error || "重置失败"));
  };

  const submitSelf = () => {
    if (!oldPass) return message.warning("请输入原密码");
    if (selfPass.length < 8) return message.warning("新密码至少 8 位，且不能是纯数字或常见弱口令");
    if (selfPass !== selfPass2) return message.warning("两次输入的新密码不一致");
    changePassword(oldPass, selfPass)
      .then(() => {
        message.success("密码已修改，请用新密码重新登录");
        setSelfOpen(false);
        setOldPass("");
        setSelfPass("");
        setSelfPass2("");
        // 密码变更会让该账号全部会话失效，这里主动清本地 token 回登录页
        clearAuth();
        navigate("/login", { replace: true });
      })
      .catch((e) => message.error(e?.response?.data?.error || "修改失败"));
  };

  const changeRole = (u: AuthUser, role: string) => {
    if (role === u.role) return;
    updateUserRole(u.username, role)
      .then(() => {
        message.success(`${u.username} 已设为${roleLabel(role)}`);
        // 改的如果是自己，同步一下本地角色（可能失去管理员权限）
        if (user && u.username === user.username) {
          setUser({ ...user, role });
        }
        load();
      })
      .catch((e) => message.error(e?.response?.data?.error || "修改角色失败"));
  };

  const remove = (u: AuthUser) => {
    modal.confirm({
      title: `删除账号 ${u.username}？`,
      content: "该账号将立即无法登录，已登录的会话会在下次请求后失效。",
      okText: "删除",
      okButtonProps: { danger: true },
      onOk: () =>
        deleteUser(u.username)
          .then(() => {
            message.success("已删除");
            load();
          })
          .catch((e) => message.error(e?.response?.data?.error || "删除失败")),
    });
  };

  const columns: ColumnsType<AuthUser> = [
    {
      title: "用户名",
      dataIndex: "username",
      render: (v: string) => (
        <span className="flex items-center gap-1.5 text-sm text-content">
          <UserRound className="h-3.5 w-3.5 text-content-faint" />
          {v}
          {user?.username === v && (
            <Tag className="ml-1" color="blue">
              当前
            </Tag>
          )}
        </span>
      ),
    },
    {
      title: "角色",
      dataIndex: "role",
      width: 160,
      render: (v: string, row) => {
        if (row.isOwner) {
          return (
            <span className="flex items-center gap-1.5">
              <Tag color="gold">初始账户</Tag>
              <span className="text-xs text-content-muted">管理员</span>
            </span>
          );
        }
        return (
          <Select
            size="small"
            value={v}
            style={{ width: 110 }}
            disabled={user?.username === row.username}
            title={user?.username === row.username ? "不能降级当前登录账号" : undefined}
            onChange={(role) => changeRole(row, role)}
            options={[
              { label: "管理员", value: "admin" },
              { label: "普通用户", value: "user" },
            ]}
          />
        );
      },
    },
    {
      title: "创建时间",
      dataIndex: "createdAt",
      width: 180,
      render: (v: number) => (
        <span className="text-xs text-content-muted">
          {v ? new Date(v * 1000).toLocaleString() : "—"}
        </span>
      ),
    },
    {
      title: "操作",
      width: 120,
      render: (_, row) => (
        <div className="flex items-center gap-1">
          <button
            type="button"
            title={
              row.isOwner
                ? "初始账户的密码只能由该账号自己修改"
                : row.username === user?.username
                  ? "修改自己的密码请用右上角「修改我的密码」"
                  : "重置密码"
            }
            disabled={row.isOwner || row.username === user?.username}
            onClick={() => {
              setResetTarget(row.username);
              setResetPass("");
            }}
            className="flex h-6 w-6 cursor-pointer items-center justify-center rounded text-content-muted transition-colors hover:bg-surface-raised hover:text-content disabled:cursor-not-allowed disabled:opacity-30"
          >
            <KeyRound className="h-3.5 w-3.5" />
          </button>
          <button
            type="button"
            title={
              row.isOwner
                ? "初始账户不可删除"
                : user?.username === row.username
                  ? "不能删除当前登录账号"
                  : "删除账号"
            }
            disabled={row.isOwner || user?.username === row.username}
            onClick={() => remove(row)}
            className="flex h-6 w-6 cursor-pointer items-center justify-center rounded text-danger transition-colors hover:bg-danger/10 disabled:cursor-not-allowed disabled:opacity-30"
          >
            <Trash2 className="h-3.5 w-3.5" />
          </button>
        </div>
      ),
    },
  ];

  return (
    <div className="space-y-6">
      {/* 当前账号 */}
      <Pane title="当前账号" desc="登录身份与密码。密码只存 bcrypt 哈希，忘了只能重置。">
        <div className="flex flex-wrap items-center gap-3">
          <span className="flex h-9 w-9 items-center justify-center rounded-full bg-primary-subtle">
            <ShieldCheck className="h-4 w-4 text-primary" />
          </span>
          <div>
            <p className="text-sm font-medium text-content">{user?.username ?? "—"}</p>
            <p className="text-xs text-content-muted">
              {user
                ? roleLabel(user.role) + (user.isOwner ? " · 初始账户" : "")
                : "未登录"}
            </p>
          </div>
          <Button className="ml-auto" onClick={() => setSelfOpen(true)} disabled={!user}>
            修改我的密码
          </Button>
        </div>
      </Pane>

      {/* 账号列表（仅管理员） */}
      {isAdmin ? (
        <Pane
          title="账号管理"
          desc="可把普通用户设为管理员，管理员同样能管理其他账号；初始账户不可删除、不可降级，其密码也只能由它自己修改，避免把自己锁在门外。"
          extra={
            <Button type="primary" icon={<Plus className="h-3.5 w-3.5" />} onClick={() => setCreateOpen(true)}>
              新增账号
            </Button>
          }
        >
          <Table<AuthUser>
            rowKey="username"
            size="small"
            loading={loading}
            columns={columns}
            dataSource={users}
            pagination={false}
          />
        </Pane>
      ) : (
        <Pane title="账号管理" desc="只有管理员可以查看和管理其他账号。">
          <p className="text-xs text-content-muted">
            当前账号是普通用户，如需新增账号或重置他人密码，请联系管理员。
          </p>
        </Pane>
      )}

      {/* 新增账号 */}
      <Modal
        title="新增账号"
        open={createOpen}
        onCancel={() => setCreateOpen(false)}
        onOk={submitCreate}
        confirmLoading={saving}
        okText="创建"
       
      >
        <div className="space-y-3 py-2">
          <Input
            placeholder="用户名（不能包含空格）"
            value={newName}
            onChange={(e) => setNewName(e.target.value)}
          />
          <Input.Password
            placeholder="初始密码（至少 8 位，非纯数字）"
            value={newPass}
            onChange={(e) => setNewPass(e.target.value)}
          />
          <Select
            value={newRole}
            onChange={setNewRole}
            style={{ width: "100%" }}
            options={[
              { label: "普通用户", value: "user" },
              { label: "管理员", value: "admin" },
            ]}
          />
        </div>
      </Modal>

      {/* 重置他人密码 */}
      <Modal
        title={`重置 ${resetTarget ?? ""} 的密码`}
        open={!!resetTarget}
        onCancel={() => setResetTarget(null)}
        onOk={submitReset}
        okText="重置"
       
      >
        <div className="py-2">
          <Input.Password
            placeholder="新密码（至少 8 位，非纯数字）"
            value={resetPass}
            onChange={(e) => setResetPass(e.target.value)}
          />
        </div>
      </Modal>

      {/* 修改自己的密码 */}
      <Modal
        title="修改我的密码"
        open={selfOpen}
        onCancel={() => setSelfOpen(false)}
        onOk={submitSelf}
        okText="保存"
       
      >
        <div className="space-y-3 py-2">
          <Input.Password
            placeholder="原密码"
            value={oldPass}
            onChange={(e) => setOldPass(e.target.value)}
          />
          <Input.Password
            placeholder="新密码（至少 8 位，非纯数字）"
            value={selfPass}
            onChange={(e) => setSelfPass(e.target.value)}
          />
          <Input.Password
            placeholder="再次输入新密码"
            value={selfPass2}
            onChange={(e) => setSelfPass2(e.target.value)}
          />
        </div>
      </Modal>
    </div>
  );
}

function Pane({
  title,
  desc,
  extra,
  children,
}: {
  title: string;
  desc?: string;
  extra?: React.ReactNode;
  children: React.ReactNode;
}) {
  return (
    <section className="rounded-xl border border-line bg-surface-panel">
      <header className="flex items-start gap-3 border-b border-line px-4 py-3">
        <div className="min-w-0">
          <h3 className="text-sm font-semibold text-content">{title}</h3>
          {desc && <p className="mt-0.5 text-xs text-content-muted">{desc}</p>}
        </div>
        {extra && <div className="ml-auto shrink-0">{extra}</div>}
      </header>
      <div className="p-4">{children}</div>
    </section>
  );
}
