import { useNavigate } from "react-router-dom";
import { Compass } from "lucide-react";
import { Button } from "antd";
import EmptyState from "../components/ui/EmptyState";

/** 未知路由兜底页：之前会渲染整页空白（body 里什么都没有），用户既不知道出错也没有退路。 */
export default function NotFoundPage() {
  const navigate = useNavigate();
  return (
    <div className="omni-panel omni-dots m-5">
      <EmptyState
        icon={<Compass className="h-4 w-4" />}
        title="页面不存在"
        description="地址可能已经变更或被删除。返回连接管理，从左侧栏选择要打开的工作台。"
        action={
          <div className="flex items-center gap-2">
            <Button type="primary" onClick={() => navigate("/connections")}>
              返回连接管理
            </Button>
            <Button onClick={() => navigate(-1)}>返回上一页</Button>
          </div>
        }
      />
    </div>
  );
}
