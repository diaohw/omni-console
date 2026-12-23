import { TARGETS, dbPage } from "./live.mjs";
import { clearSink, currentImport, canonicalPage } from "./baseline-current.mjs";

const t = TARGETS[1];
for (const f of ["json", "xlsx"]) {
  await clearSink(t);
  await currentImport(t, f);
  const a = await dbPage(t, t.schema, t.source, 1000);
  const b = await dbPage(t, t.schema, t.sink, 1000);
  console.log("=====", f, "source:");
  for (const r of a.rows) console.log(JSON.stringify(r));
  console.log("=====", f, "sink:");
  for (const r of b.rows) console.log(JSON.stringify(r));
  const ca = canonicalPage(a), cb = canonicalPage(b);
  for (let i = 0; i < ca.length; i++) if (ca[i] !== cb[i]) { console.log("DIFF", i, "\n SRC", ca[i], "\n SNK", cb[i]); break; }
}
