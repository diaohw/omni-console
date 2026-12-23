// 清空 UI 导入目标表（sink），给下一格式重复使用。用法：node ui-clear.mjs mysql
import { TARGETS } from "./live.mjs";
import { clearSink } from "./baseline-current.mjs";

const kind = process.argv[2] ?? "mysql";
const t = TARGETS.find((x) => x.kind === kind);
if (!t) throw new Error("unknown target " + kind);
await clearSink(t);
console.log("cleared " + kind + "." + t.sink);
