import { Button } from "antd";
import { Unplug } from "lucide-react";
import EmptyState from "./EmptyState";

/**
 * 连接离线空态：只给「不在线」的状态与重试入口，不展开具体原因
 * （使用控制台的人会自行排查服务是否启动、端口是否监听）。
 */
export default function ConnOffline({ onRetry }: { onRetry: () => void }) {
  return (
    <div className="flex h-full flex-1 flex-col">
      <EmptyState
        icon={<Unplug className="h-5 w-5" />}
        title="连接不在线"
        action={
          <Button size="small" onClick={onRetry}>
            重试
          </Button>
        }
      />
    </div>
  );
}
