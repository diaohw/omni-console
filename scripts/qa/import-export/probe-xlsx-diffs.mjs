import { TARGETS } from "./live.mjs";
import { compare } from "./baseline-current.mjs";
const t = TARGETS.find(x => x.kind === process.argv[2]);
const c = await compare(t);
let n = 0; for (let i=0;i<Math.max(c.src.length,c.sink.length);i++) if (c.src[i]!==c.sink[i]) n++;
console.log(JSON.stringify({kind: t.kind, same: c.same, rows: c.src.length, sinkRows: c.sink.length, mismatches: n}));
for (let i=0;i<Math.max(c.src.length,c.sink.length);i++) if (c.src[i]!==c.sink[i]) { console.log("A", c.src[i].slice(0,220)); console.log("B", c.sink[i].slice(0,220)); }
