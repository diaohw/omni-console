import type { ITheme } from "@xterm/xterm";
import type { ThemePalette } from "./palettes";

/**
 * xterm 不吃 CSS 变量，必须显式喂一份 ITheme。
 *
 * 做法：背景 / 前景 / 光标 / 选区跟随当前主题，ANSI 16 色按明暗各固定一套
 * （取值参照 GitHub Primer 的终端配色）。不能只用一套 ANSI：
 * 深底那套的颜色是为暗背景提亮过的，铺到白底上会发灰、对比度不够；
 * 反之浅底那套放到黑底上会糊成一团。
 */

const ANSI_DARK = {
  black: "#484f58",
  red: "#ff7b72",
  green: "#3fb950",
  yellow: "#d29922",
  blue: "#58a6ff",
  magenta: "#bc8cff",
  cyan: "#39c5cf",
  white: "#b1bac4",
  brightBlack: "#6e7681",
  brightRed: "#ffa198",
  brightGreen: "#56d364",
  brightYellow: "#e3b341",
  brightBlue: "#79c0ff",
  brightMagenta: "#d2a8ff",
  brightCyan: "#56d4dd",
  brightWhite: "#f0f6fc",
};

const ANSI_LIGHT = {
  black: "#24292f",
  red: "#cf222e",
  green: "#116329",
  yellow: "#4d2d00",
  blue: "#0969da",
  magenta: "#8250df",
  cyan: "#1b7c83",
  white: "#6e7781",
  brightBlack: "#57606a",
  brightRed: "#a40e26",
  brightGreen: "#1a7f37",
  brightYellow: "#633c01",
  brightBlue: "#218bff",
  brightMagenta: "#a475f9",
  brightCyan: "#3192aa",
  brightWhite: "#8c959f",
};

export function buildTerminalTheme(p: ThemePalette): ITheme {
  return {
    // 用工作区底色而不是面板色：终端是"内容区"，比面板再退一层，边界自然
    background: p.bgBase,
    foreground: p.text,
    cursor: p.brand,
    // 光标压住的字符要能读出来，用背景色反相
    cursorAccent: p.bgBase,
    // 选区用中性叠加：各主题的 hoverBg 透明度太低，选中一段代码会看不清
    selectionBackground: p.dark ? "rgba(255,255,255,0.20)" : "rgba(15,23,42,0.14)",
    ...(p.dark ? ANSI_DARK : ANSI_LIGHT),
  };
}
