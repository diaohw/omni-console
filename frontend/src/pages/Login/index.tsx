import { toastError } from "../../lib/toast";
import { useState } from "react";
import { useNavigate } from "react-router-dom";
import { Boxes } from "lucide-react";
import { App, Button, Input } from "antd";
import { login } from "../../api/auth";
import { useAuthStore } from "../../stores/authStore";

export default function LoginPage() {
  const { message } = App.useApp();
  const navigate = useNavigate();
  const setUser = useAuthStore((s) => s.setUser);
  const [username, setUsername] = useState("");
  const [password, setPassword] = useState("");

  const doLogin = () => {
    if (!username.trim() || !password) {
      message.warning("请输入用户名与密码");
      return;
    }
    login(username.trim(), password)
      .then((r) => {
        localStorage.setItem("omni.auth.token", r.token);
        setUser({
          id: "",
          username: r.username,
          role: r.role,
          createdAt: 0,
        });
        navigate("/connections");
      })
      .catch((e) => {
        toastError("登录失败，请检查用户名密码", e);
      });
  };

  return (
    <div className="flex h-screen items-center justify-center bg-surface">
      <div className="w-80 rounded-2xl border border-line bg-surface-panel p-8 shadow-glow">
        <div className="mb-6 flex flex-col items-center">
          <span className="flex h-12 w-12 items-center justify-center rounded-xl brand-gradient shadow-glow">
            <Boxes className="h-6 w-6 text-white" />
          </span>
          <h1 className="mt-3 text-lg font-semibold text-content">Omni Console</h1>
          <p className="mt-1 text-xs text-content-muted">统一运维管理工具</p>
        </div>

        <div className="space-y-3">
          <Input
            value={username}
            onChange={(e) => setUsername(e.target.value)}
            placeholder="用户名"
          />
          <Input.Password
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            placeholder="密码"
            onPressEnter={doLogin}
          />
          <Button type="primary" block onClick={doLogin}>
            登录
          </Button>
        </div>

        <p className="mt-5 text-center text-xs text-content-faint">
          账号密码由部署方初始化，忘记可让管理员重置
        </p>
      </div>
    </div>
  );
}
