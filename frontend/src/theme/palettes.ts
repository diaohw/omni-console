/**
 * 主题色板：每套主题是一份完整配色（明暗属性写在 dark 字段里），
 * 而不是「亮色 + 若干主色」的组合，避免主题数量膨胀成 M×N。
 *
 * 这里的色值必须与 src/index.css 中同名 [data-theme="..."] 块严格同值：
 * CSS 负责 tailwind / 自定义组件的 --color-* 变量，本文件负责 antd Design Token。
 * 两者是同一套设计令牌的两种消费形式，改色请两边一起改。
 */

export type ThemeId =
  | "light"
  | "sand"
  | "github-light"
  | "dark"
  | "midnight"
  | "forest"
  | "amber"
  | "github-dark"
  | "github-dimmed";

/** 用户可选的值：具体主题，或跟随系统在经典浅色/经典深色之间自动切 */
export type ThemeChoice = ThemeId | "system";

export interface ThemePalette {
  id: ThemeId;
  name: string;
  desc: string;
  /** 这套主题本身是深色还是浅色，决定 antd 算法与编辑器主题 */
  dark: boolean;
  /** 外观页预览色块：底色 / 面板 / 主色 */
  preview: [string, string, string];

  brand: string;
  brandHover: string;
  /** 输入类控件聚焦时的外发光 */
  ring: string;

  bgBase: string;
  bgLayout: string;
  bgContainer: string;
  bgElevated: string;
  /** Tooltip / 浮层的底 */
  tooltipBg: string;

  border: string;
  borderSecondary: string;

  text: string;
  textSecondary: string;
  textTertiary: string;
  textQuaternary: string;

  fillSecondary: string;
  fillTertiary: string;
  fillQuaternary: string;

  tableHeader: string;
  hoverBg: string;

  success: string;
  warning: string;
  error: string;
}

export const THEMES: ThemePalette[] = [
  {
    id: "light",
    name: "经典浅色",
    desc: "冷白底 + 蓝主色，默认配色",
    dark: false,
    preview: ["#f4f6fa", "#ffffff", "#2563eb"],
    brand: "#2563eb",
    brandHover: "#3b82f6",
    ring: "rgba(37,99,235,0.12)",
    bgBase: "#f4f6fa",
    bgLayout: "#f4f6fa",
    bgContainer: "#ffffff",
    bgElevated: "#ffffff",
    tooltipBg: "#0d1526",
    border: "#e2e8f1",
    borderSecondary: "#edf2f8",
    text: "#0d1526",
    textSecondary: "#42526e",
    textTertiary: "#64748b",
    textQuaternary: "#94a3b8",
    fillSecondary: "rgba(15,23,42,0.055)",
    fillTertiary: "rgba(15,23,42,0.035)",
    fillQuaternary: "rgba(15,23,42,0.02)",
    tableHeader: "#f7f9fc",
    hoverBg: "rgba(37,99,235,0.045)",
    success: "#059669",
    warning: "#d97706",
    error: "#dc2626",
  },
  {
    id: "sand",
    name: "暖砂",
    desc: "米白纸张底 + 赭石主色，长时间阅读不刺眼",
    dark: false,
    preview: ["#faf7f2", "#fffdf9", "#b45309"],
    brand: "#b45309",
    brandHover: "#d97706",
    ring: "rgba(180,83,9,0.12)",
    bgBase: "#faf7f2",
    bgLayout: "#faf7f2",
    bgContainer: "#fffdf9",
    bgElevated: "#fffdf9",
    tooltipBg: "#2b2114",
    border: "#e8e0d3",
    borderSecondary: "#f1ebe2",
    text: "#201a12",
    textSecondary: "#5a4c3a",
    textTertiary: "#7a6c58",
    textQuaternary: "#a39682",
    fillSecondary: "rgba(60,45,20,0.055)",
    fillTertiary: "rgba(60,45,20,0.035)",
    fillQuaternary: "rgba(60,45,20,0.02)",
    tableHeader: "#f6f1e8",
    hoverBg: "rgba(180,83,9,0.05)",
    success: "#047857",
    warning: "#ca8a04",
    error: "#be2c20",
  },
  {
    // 取值参照 GitHub Primer 的 light default：纯白画布 + subtle 灰底分区
    id: "github-light",
    name: "GitHub 日光",
    desc: "纯白画布 + 冷灰边框，层次靠灰阶不靠阴影",
    dark: false,
    preview: ["#f6f8fa", "#ffffff", "#0969da"],
    brand: "#0969da",
    brandHover: "#218bff",
    ring: "rgba(9,105,218,0.12)",
    bgBase: "#ffffff",
    bgLayout: "#f6f8fa",
    bgContainer: "#ffffff",
    bgElevated: "#ffffff",
    tooltipBg: "#1f2328",
    border: "#d1d9e0",
    borderSecondary: "#d8dee4",
    text: "#1f2328",
    textSecondary: "#59636e",
    textTertiary: "#6e7781",
    textQuaternary: "#8c959f",
    fillSecondary: "rgba(31,35,40,0.06)",
    fillTertiary: "rgba(31,35,40,0.04)",
    fillQuaternary: "rgba(31,35,40,0.025)",
    tableHeader: "#f6f8fa",
    hoverBg: "rgba(9,105,218,0.06)",
    success: "#1a7f37",
    warning: "#9a6700",
    error: "#d1242f",
  },
  {
    id: "dark",
    name: "经典深色",
    desc: "蓝黑底 + 蓝主色，默认深色方案",
    dark: true,
    preview: ["#080d16", "#0e1522", "#3b82f6"],
    brand: "#3b82f6",
    brandHover: "#60a5fa",
    ring: "rgba(59,130,246,0.16)",
    bgBase: "#080d16",
    bgLayout: "#080d16",
    bgContainer: "#0e1522",
    bgElevated: "#162030",
    tooltipBg: "#1c2738",
    border: "#1e2a3c",
    borderSecondary: "#161f2e",
    text: "#e2e8f0",
    textSecondary: "#94a3b8",
    textTertiary: "#718096",
    textQuaternary: "#475569",
    fillSecondary: "rgba(255,255,255,0.06)",
    fillTertiary: "rgba(255,255,255,0.04)",
    fillQuaternary: "rgba(255,255,255,0.025)",
    tableHeader: "#111a29",
    hoverBg: "rgba(59,130,246,0.09)",
    success: "#10b981",
    warning: "#f59e0b",
    error: "#f87171",
  },
  {
    id: "midnight",
    name: "午夜靛",
    desc: "深靛底 + 紫蓝主色，夜间观感更柔",
    dark: true,
    preview: ["#090a18", "#0f1124", "#6366f1"],
    brand: "#6366f1",
    brandHover: "#818cf8",
    ring: "rgba(99,102,241,0.18)",
    bgBase: "#090a18",
    bgLayout: "#090a18",
    bgContainer: "#0f1124",
    bgElevated: "#181b35",
    tooltipBg: "#1c1f3d",
    border: "#232645",
    borderSecondary: "#1a1c36",
    text: "#e6e6f5",
    textSecondary: "#a5a6c9",
    textTertiary: "#7c7ea6",
    textQuaternary: "#565880",
    fillSecondary: "rgba(255,255,255,0.06)",
    fillTertiary: "rgba(255,255,255,0.04)",
    fillQuaternary: "rgba(255,255,255,0.025)",
    tableHeader: "#12142a",
    hoverBg: "rgba(99,102,241,0.10)",
    success: "#34d399",
    warning: "#fbbf24",
    error: "#fb7185",
  },
  {
    id: "forest",
    name: "墨林",
    desc: "墨绿底 + 翠绿主色，状态色对比更清晰",
    dark: true,
    preview: ["#071310", "#0b1d18", "#10b981"],
    brand: "#10b981",
    brandHover: "#34d399",
    ring: "rgba(16,185,129,0.16)",
    bgBase: "#071310",
    bgLayout: "#071310",
    bgContainer: "#0b1d18",
    bgElevated: "#132b24",
    tooltipBg: "#142e26",
    border: "#1d3b31",
    borderSecondary: "#16302a",
    text: "#dcefe8",
    textSecondary: "#9dc3b6",
    textTertiary: "#6f9389",
    textQuaternary: "#4c6b62",
    fillSecondary: "rgba(255,255,255,0.055)",
    fillTertiary: "rgba(255,255,255,0.035)",
    fillQuaternary: "rgba(255,255,255,0.022)",
    tableHeader: "#0d2119",
    hoverBg: "rgba(16,185,129,0.09)",
    success: "#34d399",
    warning: "#fbbf24",
    error: "#fb7185",
  },
  {
    id: "amber",
    name: "琥珀终端",
    desc: "石墨黑底 + 琥珀主色，复古终端观感",
    dark: true,
    preview: ["#0b0b0d", "#131316", "#f59e0b"],
    brand: "#f59e0b",
    brandHover: "#fbbf24",
    ring: "rgba(245,158,11,0.16)",
    bgBase: "#0b0b0d",
    bgLayout: "#0b0b0d",
    bgContainer: "#131316",
    bgElevated: "#1c1c21",
    tooltipBg: "#24242a",
    border: "#2a2a31",
    borderSecondary: "#212127",
    text: "#ecedf0",
    textSecondary: "#a8a9b2",
    textTertiary: "#7d7e88",
    textQuaternary: "#585963",
    fillSecondary: "rgba(255,255,255,0.055)",
    fillTertiary: "rgba(255,255,255,0.035)",
    fillQuaternary: "rgba(255,255,255,0.022)",
    tableHeader: "#17171b",
    hoverBg: "rgba(245,158,11,0.08)",
    success: "#4ade80",
    warning: "#eab308",
    error: "#f43f5e",
  },
  {
    // GitHub Primer dark default：inset / default / subtle 三层画布
    id: "github-dark",
    name: "GitHub 暗夜",
    desc: "蓝黑画布 + 高亮蓝主色，对比清晰",
    dark: true,
    preview: ["#0d1117", "#161b22", "#58a6ff"],
    brand: "#58a6ff",
    brandHover: "#79c0ff",
    ring: "rgba(88,166,255,0.16)",
    bgBase: "#0d1117",
    bgLayout: "#0d1117",
    bgContainer: "#161b22",
    bgElevated: "#21262d",
    tooltipBg: "#30363d",
    border: "#30363d",
    borderSecondary: "#21262d",
    text: "#e6edf3",
    textSecondary: "#8d96a0",
    textTertiary: "#7d8590",
    textQuaternary: "#6e7681",
    fillSecondary: "rgba(255,255,255,0.07)",
    fillTertiary: "rgba(255,255,255,0.045)",
    fillQuaternary: "rgba(255,255,255,0.03)",
    tableHeader: "#161b22",
    hoverBg: "rgba(88,166,255,0.09)",
    success: "#3fb950",
    warning: "#d29922",
    error: "#f85149",
  },
  {
    // GitHub Primer dark dimmed：官方定义的「降低对比度」版本，长时间看日志最省眼
    id: "github-dimmed",
    name: "GitHub 暮色",
    desc: "低对比护眼版，灰底 + 柔化文字，久盯不累",
    dark: true,
    preview: ["#22272e", "#2d333b", "#539bf5"],
    brand: "#539bf5",
    brandHover: "#6cb6ff",
    ring: "rgba(83,155,245,0.16)",
    bgBase: "#22272e",
    bgLayout: "#22272e",
    bgContainer: "#2d333b",
    bgElevated: "#373e47",
    tooltipBg: "#444c56",
    border: "#444c56",
    borderSecondary: "#373e47",
    text: "#adbac7",
    textSecondary: "#909dab",
    textTertiary: "#768390",
    textQuaternary: "#636e7b",
    fillSecondary: "rgba(255,255,255,0.06)",
    fillTertiary: "rgba(255,255,255,0.04)",
    fillQuaternary: "rgba(255,255,255,0.025)",
    tableHeader: "#2d333b",
    hoverBg: "rgba(83,155,245,0.09)",
    success: "#57ab5a",
    warning: "#c69026",
    error: "#e5534b",
  },
];

export const THEME_IDS = THEMES.map((t) => t.id) as ThemeId[];

const BY_ID = new Map<string, ThemePalette>(THEMES.map((t) => [t.id, t]));

/** 越界值一律回落到经典浅色，旧版本存下的未知主题不会白屏 */
export function getPalette(id: string | undefined | null): ThemePalette {
  return (id && BY_ID.get(id)) || BY_ID.get("light")!;
}

export function isThemeId(v: unknown): v is ThemeId {
  return typeof v === "string" && BY_ID.has(v);
}

/** 服务端偏好里存的是 themeMode，取值可能是主题 id 或 system */
export function isThemeChoice(v: unknown): v is ThemeChoice {
  return v === "system" || isThemeId(v);
}

/** 跟随系统时用的两套基准主题 */
export const FOLLOW_LIGHT: ThemeId = "light";
export const FOLLOW_DARK: ThemeId = "dark";
