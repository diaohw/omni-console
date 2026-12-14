import type { ReactNode } from "react";
import ConnBar from "../ui/ConnBar";
import { ResizableAside } from "../layout/WorkspaceSplit";
import type { ConnConfig } from "../../types";

type DomainLayoutProps = {
  conn: ConnConfig | undefined;
  /** ConnBar 右侧附加内容（健康状态等） */
  extra?: ReactNode;
  /** 左栏节点列表 */
  aside: ReactNode;
  asideKey: string;
  asideWidth?: number;
  /** 暂时收起左栏（例如 ES 首页展示集群概览时，把整幅宽度让给概览与索引目录） */
  hideAside?: boolean;
  /** 点击顶部连接名：回到该连接的首页；不传则连接名不可点 */
  onTitleClick?: () => void;
  /** 连接名后的当前位置，如当前选中的索引；不传则不显示 */
  titlePath?: string;
  children: ReactNode;
};

/**
 * 能力域页面的统一骨架：ConnBar + 可拖拽左栏 + 主工作区。
 * Mongo / Elasticsearch 之前各抄一份，样式和行为难免走形，现在共用这一个。
 */
export default function DomainLayout({
  conn,
  extra,
  aside,
  asideKey,
  asideWidth = 256,
  hideAside = false,
  onTitleClick,
  titlePath,
  children,
}: DomainLayoutProps) {
  return (
    <div className="flex h-full flex-col">
      <ConnBar conn={conn} extra={extra} onTitleClick={onTitleClick} path={titlePath} />
      <div className="flex min-h-0 flex-1">
        {!hideAside && (
          <ResizableAside defaultWidth={asideWidth} persistKey={asideKey}>
            {aside}
          </ResizableAside>
        )}
        <div className="flex min-w-0 flex-1 flex-col">{children}</div>
      </div>
    </div>
  );
}