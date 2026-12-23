import { TARGETS, dbPage, dbColumns, dbQuery } from "./live.mjs";
import { compare, canonicalPage } from "./baseline-current.mjs";
const t = TARGETS[1];
const c = await compare(t);
console.log("same", c.same, "src", c.srcCount, "sink", c.sinkCount);
const src = canonicalPage(await dbPage(t, t.schema, t.source));
const sink = canonicalPage(await dbPage(t, t.schema, t.sink));
for (let i = 0; i < Math.max(src.length, sink.length); i++) {
  if (src[i] !== sink[i]) console.log("DIFF", i, "\n src:", JSON.stringify(src[i]).slice(0, 700), "\n sink:", JSON.stringify(sink[i]).slice(0, 700));
}
const page = await dbPage(t, t.schema, t.source);
console.log("cols", page.columns.map(c => c.name + ":" + c.dataType).join(", "));
console.log("row5 raw", JSON.stringify(page.rows[4]));

