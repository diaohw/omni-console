import { theme } from "antd";
import type { ThemeConfig } from "antd";

/**
 * 两套主题（亮色 / 暗色）的 antd Design Token。
 * 设计语言：Console —— 13px 基准、32px 控件、8px 圆角、1px 细边框分区，
 * 主色只承担交互态，不用大面积色块。与 index.css 的 --color-* 变量严格同值。
 */

// ---- 暗色 ----
const DARK = {
  brand: "#3b82f6",
  brandHover: "#60a5fa",
  bgBase: "#080d16",
  bgLayout: "#080d16",
  bgContainer: "#0e1522",
  bgElevated: "#162030",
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
};

// ---- 亮色 ----
const LIGHT = {
  brand: "#2563eb",
  brandHover: "#3b82f6",
  bgBase: "#f4f6fa",
  bgLayout: "#f4f6fa",
  bgContainer: "#ffffff",
  bgElevated: "#ffffff",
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
};

function buildTokens(c: typeof DARK | typeof LIGHT) {
  return {
    colorPrimary: c.brand,
    colorInfo: c.brand,
    colorLink: c.brand,
    colorSuccess: c.success,
    colorWarning: c.warning,
    colorError: c.error,

    colorBgBase: c.bgBase,
    colorBgLayout: c.bgLayout,
    colorBgContainer: c.bgContainer,
    colorBgElevated: c.bgElevated,
    colorBgSpotlight: c.bgElevated,

    colorBorder: c.border,
    colorBorderSecondary: c.borderSecondary,

    colorText: c.text,
    colorTextSecondary: c.textSecondary,
    colorTextTertiary: c.textTertiary,
    colorTextQuaternary: c.textQuaternary,

    colorFillSecondary: c.fillSecondary,
    colorFillTertiary: c.fillTertiary,
    colorFillQuaternary: c.fillQuaternary,

    borderRadius: 8,
    borderRadiusLG: 10,
    borderRadiusSM: 6,
    borderRadiusXS: 4,
    fontSize: 13,
    controlHeight: 32,
    controlHeightLG: 36,
    controlHeightSM: 26,
    lineWidth: 1,
    wireframe: false,
    motionDurationMid: "0.15s",
    motionEaseInOut: "cubic-bezier(0.4, 0, 0.2, 1)",
    boxShadowSecondary: "var(--shadow-pop)",
    fontFamily:
      '"PingFang SC", "Microsoft YaHei", "Segoe UI", system-ui, -apple-system, sans-serif',
  };
}

export function buildAntdTheme(dark: boolean): ThemeConfig {
  const c = dark ? DARK : LIGHT;

  return {
    algorithm: dark ? theme.darkAlgorithm : theme.defaultAlgorithm,
    token: buildTokens(c),
    components: {
      Layout: {
        bodyBg: c.bgLayout,
        headerBg: c.bgContainer,
        siderBg: c.bgContainer,
        footerBg: c.bgLayout,
      },
      Menu: {
        itemBg: "transparent",
        subMenuItemBg: "transparent",
        itemSelectedBg: c.fillSecondary,
        itemHoverBg: c.fillTertiary,
        itemHeight: 34,
        itemMarginInline: 6,
        itemBorderRadius: 6,
        iconSize: 15,
      },
      Table: {
        headerBg: c.tableHeader,
        headerColor: c.textTertiary,
        headerSplitColor: "transparent",
        rowHoverBg: c.hoverBg,
        borderColor: c.borderSecondary,
        cellPaddingBlockSM: 5,
        cellPaddingInlineSM: 10,
        cellPaddingBlock: 9,
        cellPaddingInline: 12,
        footerBg: c.tableHeader,
      },
      Card: {
        colorBgContainer: c.bgContainer,
        colorBorderSecondary: c.borderSecondary,
        paddingLG: 16,
        headerHeight: 44,
        headerFontSize: 13,
      },
      Modal: {
        contentBg: c.bgContainer,
        headerBg: c.bgContainer,
        footerBg: "transparent",
        titleFontSize: 15,
        borderRadiusLG: 12,
      },
      Drawer: {
        colorBgElevated: c.bgContainer,
      },
      Input: {
        activeBorderColor: c.brand,
        hoverBorderColor: c.brandHover,
        activeShadow: `0 0 0 3px ${dark ? "rgba(59,130,246,0.16)" : "rgba(37,99,235,0.12)"}`,
        paddingInline: 10,
      },
      InputNumber: {
        activeBorderColor: c.brand,
        hoverBorderColor: c.brandHover,
        activeShadow: `0 0 0 3px ${dark ? "rgba(59,130,246,0.16)" : "rgba(37,99,235,0.12)"}`,
      },
      Select: {
        optionSelectedBg: c.fillSecondary,
        optionActiveBg: c.fillTertiary,
        optionSelectedFontWeight: 500,
        optionPadding: "5px 10px",
      },
      Tabs: {
        itemColor: c.textTertiary,
        itemSelectedColor: c.text,
        itemHoverColor: c.text,
        inkBarColor: c.brand,
        titleFontSize: 12.5,
        horizontalItemPadding: "8px 0",
        horizontalItemGutter: 20,
      },
      Button: {
        defaultBg: c.bgContainer,
        defaultBorderColor: c.border,
        defaultColor: c.text,
        primaryShadow: "none",
        defaultShadow: "none",
        dangerShadow: "none",
        fontWeight: 500,
        paddingInline: 12,
        contentFontSizeSM: 12,
      },
      Tag: {
        defaultBg: c.fillTertiary,
        defaultColor: c.textSecondary,
        borderRadiusSM: 4,
        fontSizeSM: 11,
        lineHeightSM: 1.6,
      },
      Tooltip: {
        colorBgSpotlight: dark ? "#1c2738" : "#0d1526",
        fontSize: 12,
        borderRadius: 6,
      },
      Message: {
        contentBg: c.bgElevated,
      },
      Segmented: {
        itemSelectedBg: c.bgContainer,
        itemSelectedColor: c.text,
        trackBg: c.fillTertiary,
        itemColor: c.textTertiary,
        borderRadius: 6,
      },
      Dropdown: {
        paddingBlock: 4,
      },
      Divider: {
        colorSplit: c.borderSecondary,
        marginLG: 12,
      },
      Switch: {
        colorPrimary: c.brand,
      },
      Form: {
        labelFontSize: 12,
        labelColor: c.textSecondary,
        itemMarginBottom: 16,
        verticalLabelPadding: "0 0 4px",
      },
    },
  };
}