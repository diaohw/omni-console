// 对比 UI 导入后的 sink 表与 source 表数据（规范化后）。用法：node ui-verify.mjs mysql csv-ui
import { TARGETS } from "./live.mjs";
import { compare, canonicalPage } from "./baseline-current.mjs";

const [kind = "mysql", label = "ui"] = process.argv.slice(2);
const t = TARGETS.find((x) => x.kind === kind);
if (!t) throw new Error("unknown target " + kind);
const cmp = await compare(t);
const out = { kind, label, same: cmp.same, src: cmp.srcCount, sink: cmp.sinkCount };
if (!cmp.same) {
  const diffs = [];
  const n = Math.max(cmp.src.length, cmp.sink.length);
  for (let i = 0; i < n; i++) {
    if (cmp.src[i] !== cmp.sink[i]) {
      diffs.push({ i, src: cmp.src[i] ?? null, sink: cmp.sink[i] ?? null });
      if (diffs.length >= 4) break;
    }
  }
  out.diffs = diffs;
}
console.log(JSON.stringify(out));
