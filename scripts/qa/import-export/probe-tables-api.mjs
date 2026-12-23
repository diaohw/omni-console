import {TARGETS,dbGet,DB} from "./live.mjs";
const t=TARGETS[0];
try {
  const r=await dbGet(t,"tables",{database:DB});
  console.log(Array.isArray(r), r.length, r.map(x=>x.name+":"+x.schema).slice(0,10));
  console.log(Object.keys(r[0]||{}));
} catch(e) { console.error("ERR", e.message); }
