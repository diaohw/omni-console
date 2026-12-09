import { useThemeStore } from "../../stores/themeStore";
import { typeMeta } from "./typeMeta";
import { cn } from "../../lib/cn";

/**
 * 连接类型的图形标识。
 * 有品牌矢量图的（MySQL / PostgreSQL / Redis / MongoDB / ES / Kafka / RabbitMQ）
 * 用 mask 上色，颜色随主题取亮/暗两档品牌色；没有的退回线性图标。
 */
export default function BrandIcon({
  type,
  size = 16,
  className,
  muted = false,
}: {
  /** 连接类型或 category，如 mysql / redis / database */
  type?: string;
  size?: number;
  className?: string;
  /** 弱化显示（如未激活的侧栏项），用文字次级色而不是品牌色 */
  muted?: boolean;
}) {
  const dark = useThemeStore((s) => s.dark);
  const meta = typeMeta(type);
  const color = muted ? undefined : dark ? meta.colorDark : meta.color;

  if (!meta.brand) {
    const Icon = meta.icon;
    return (
      <Icon
        style={{ width: size, height: size, color }}
        className={cn("shrink-0", className)}
      />
    );
  }

  return (
    <span
      aria-label={meta.label}
      role="img"
      className={cn("inline-block shrink-0", className)}
      style={{
        width: size,
        height: size,
        backgroundColor: color ?? "currentColor",
        maskImage: `url(${meta.brand})`,
        maskSize: "contain",
        maskRepeat: "no-repeat",
        maskPosition: "center",
        WebkitMaskImage: `url(${meta.brand})`,
        WebkitMaskSize: "contain",
        WebkitMaskRepeat: "no-repeat",
        WebkitMaskPosition: "center",
      }}
    />
  );
}