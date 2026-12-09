// JSON 语法校验兜底：扩展宿主里的 vscode.json 语言扩展没激活时，`getModelMarkers()` 恒为空，
// 用户写 `{"a": }` 不会得到任何红波浪线——这是从旧内核（monaco-json）迁到 vscode 内核后的能力回归。
//
// 这里用一台"最小的本地校验器"补上：JSON.parse 拿到错误位置，转成 model 的 range 塞进 markers。
// 只在探针确认原生校验缺席时才启用（见 editorKernelProbe.ts），避免和扩展宿主重复报同一处错误。

import * as monaco from "@codingame/monaco-vscode-editor-api";

const OWNER = "omni-json";

/** 从 JSON.parse 的报错文案里抠出字符偏移。V8 有三代措辞：
 *  "Unexpected token } in JSON at position 7"                      —— 带位置
 *  "Unexpected token '}', \"{\"a\": }\" is not valid JSON"          —— 不带位置，只给字符
 *  "Unexpected end of JSON input"                                  —— 文本被截断
 * 不带位置时用出错字符在文中的位置兜一下，总比一律标在第一列有用。 */
function errorOffset(message: string, text: string): number {
  const at = /at position (\d+)/.exec(message);
  if (at) return Math.min(Number(at[1]), Math.max(0, text.length - 1));

  const token = /Unexpected token '(.)'/.exec(message);
  if (token) {
    const idx = text.lastIndexOf(token[1]);
    if (idx >= 0) return idx;
  }

  if (/end of JSON input|Unterminated string/i.test(message)) {
    return Math.max(0, text.length - 1);
  }
  // 拿不到位置就标第一个字符，至少把"这篇有问题"摆出来
  return 0;
}

function computeMarkers(text: string, model: monaco.editor.ITextModel): monaco.editor.IMarkerData[] {
  if (!text.trim()) return [];
  try {
    JSON.parse(text);
    return [];
  } catch (err) {
    const message = (err as Error).message || "JSON 语法错误";
    const offset = errorOffset(message, text);
    const start = model.getPositionAt(offset);
    const end = model.getPositionAt(Math.min(offset + 1, text.length));
    return [
      {
        severity: monaco.MarkerSeverity.Error,
        message,
        source: "json",
        startLineNumber: start.lineNumber,
        startColumn: start.column,
        endLineNumber: end.lineNumber,
        endColumn: end.column,
      },
    ];
  }
}

const timers = new WeakMap<monaco.editor.ITextModel, number>();
const seen = new WeakSet<monaco.editor.ITextModel>();

function validate(model: monaco.editor.ITextModel) {
  const run = () => monaco.editor.setModelMarkers(model, OWNER, computeMarkers(model.getValue(), model));
  const prev = timers.get(model);
  if (prev) window.clearTimeout(prev);
  // 输入过程中不必每次按键都重算，120ms 足够跟上手速
  timers.set(model, window.setTimeout(run, 120));
}

function attach(model: monaco.editor.ITextModel) {
  if (seen.has(model)) return;
  if (model.getLanguageId() !== "json") return;
  seen.add(model);
  model.onDidChangeContent(() => validate(model));
  // 卸载后 timer 可能还挂着，DisposeModel 时清掉即可
  model.onWillDispose(() => {
    const t = timers.get(model);
    if (t) window.clearTimeout(t);
    timers.delete(model);
  });
  validate(model);
}

let enabled = false;

export function enableJsonFallbackDiagnostics(): void {
  if (enabled) return;
  enabled = true;
  for (const model of monaco.editor.getModels()) attach(model);
  // 页面里后创建的编辑器（切库切集合会重建 model）也要接上
  monaco.editor.onDidCreateModel((model) => attach(model));
}

export function isJsonFallbackEnabled(): boolean {
  return enabled;
}