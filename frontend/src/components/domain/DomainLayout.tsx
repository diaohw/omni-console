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
  children,
}: DomainLayoutProps) {
  return (
    <div className="flex h-full flex-col">
      <ConnBar conn={conn} extra={extra} />
      <div className="flex min-h-0 flex-1">
        <ResizableAside defaultWidth={asideWidth} persistKey={asideKey}>
          {aside}
        </ResizableAside>
        <div className="flex min-w-0 flex-1 flex-col">{children}</div>
      </div>
    </div>
  );
}