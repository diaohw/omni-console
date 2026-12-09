// 编辑器内核健康探针。
//
// 迁移到 codingame 的 vscode 内核后，"编辑器看起来能用"和"语言服务真的就位"是两件事：
// TextMate 分词依赖 onig.wasm + textmate worker，JSON 校验依赖扩展宿主里的 vscode.json 扩展。
// 任何一环在打包/离线环境（Tauri）里断掉，界面都不报错，只是默默退化成一片灰字或没有红波浪线。
// 所以启动后主动做一次体检，把结论摆到明面上，而不是等用户发现写错 SQL 没提示。
//
// 关于兜底着色（monarch）：实测在本内核里行不通，因此没有启用——
//   注册 setMonarchTokensProvider / setTokensProvider 后，编辑器会改用该 provider 分词，
//   而 vs-dark 的内置主题没有 monarch 的 token 名（keyword/string/…）对应规则，
//   结果是 SQL 从 4 种颜色（mtk1/4/5/6）退化成统一的 rgb(212,212,212)。
//   想给 monarch 配主题也不行：viewsConfig 用的是 EditorService，defineTheme 不可用
//   （standaloneThemeService.defineTheme is not a function）。
// 结论：兜底一开就是负收益，探针失败时改为明确告警。

import * as monaco from "@codingame/monaco-vscode-editor-api";
import { enableJsonFallbackDiagnostics, isJsonFallbackEnabled } from "./jsonFallback";

const SQL_SAMPLE = "SELECT id, name FROM t WHERE x = 1 AND note = 'a' -- c";
const JSON_SAMPLE = '{"a": 1, "b": true, "c": null, "d": [1, 2]}';

export interface KernelProbeReport {
  /** sql 样例里出现过的不同文字色数量，>=2 视为 TextMate 生效 */
  sqlColors: string[];
  jsonColors: string[];
  /** 原生（扩展宿主）JSON 校验是否产出 markers */
  nativeJsonDiagnostics: boolean;
  /** 是否退到了本地 JSON 校验 */
  jsonFallback: boolean;
  ok: boolean;
}

const wait = (ms: number) => new Promise<void>((r) => window.setTimeout(r, ms));

/** 用一台离屏编辑器看渲染出来的 token 颜色，比 tokenize() 可靠：
 *  tokenize 在本内核里对 sql 只回空类型、对 json 直接抛 "Not supported!"。
 *  TextMate 语法是 worker 异步加载的，刚启动时必然还是单色，所以这里要轮询，
 *  直到出现第二种颜色或超时——一次性取样会把"还没加载完"误判成"着色坏了"。 */
async function collectColors(
  language: string,
  sample: string,
  attempts = 8,
  gap = 600
): Promise<string[]> {
  const host = document.createElement("div");
  host.style.cssText = "position:fixed;left:-4000px;top:0;width:360px;height:120px;pointer-events:none;";
  document.body.appendChild(host);
  let editor: monaco.editor.IStandaloneCodeEditor | null = null;
  const read = () => {
    const colors = new Set<string>();
    host.querySelectorAll(".view-line span").forEach((el) => {
      const color = getComputedStyle(el).color;
      if (color) colors.add(color);
    });
    return [...colors];
  };
  try {
    editor = monaco.editor.create(host, {
      value: sample,
      language,
      readOnly: true,
      minimap: { enabled: false },
      scrollBeyondLastLine: false,
      automaticLayout: false,
      renderLineHighlight: "none",
      lineNumbers: "off",
      glyphMargin: false,
      folding: false,
    });
    let colors = read();
    for (let i = 0; i < attempts && colors.length < 2; i++) {
      await wait(gap);
      editor.render(true);
      colors = read();
    }
    return colors;
  } catch (err) {
    console.warn("[probe] 取词法颜色失败", language, err);
    return [];
  } finally {
    editor?.dispose();
    host.remove();
  }
}

async function hasNativeJsonDiagnostics(): Promise<boolean> {
  let model: monaco.editor.ITextModel | null = null;
  try {
    model = monaco.editor.createModel('{"a": }', "json");
    // 扩展宿主启动语言服务是异步的，给足时间；真激活了 1.2s 内一定出 marker
    await wait(1200);
    return monaco.editor.getModelMarkers({ resource: model.uri }).length > 0;
  } catch (err) {
    console.warn("[probe] JSON 校验探针失败", err);
    return false;
  } finally {
    model?.dispose();
  }
}

export async function runEditorKernelProbe(): Promise<KernelProbeReport> {
  const [sqlColors, jsonColors, nativeJsonDiagnostics] = await Promise.all([
    collectColors("sql", SQL_SAMPLE),
    collectColors("json", JSON_SAMPLE),
    hasNativeJsonDiagnostics(),
  ]);

  if (!nativeJsonDiagnostics && !isJsonFallbackEnabled()) {
    console.warn("[probe] 扩展宿主的 JSON 校验未生效，改用本地校验");
    enableJsonFallbackDiagnostics();
  }

  const report: KernelProbeReport = {
    sqlColors,
    jsonColors,
    nativeJsonDiagnostics,
    jsonFallback: isJsonFallbackEnabled(),
    ok: sqlColors.length >= 2 && jsonColors.length >= 2,
  };

  if (!report.ok) {
    console.error(
      "[probe] 语法着色未生效，编辑器会退化成单色文本。检查 onig.wasm / textmate worker 是否 200：",
      report
    );
  }
  return report;
}