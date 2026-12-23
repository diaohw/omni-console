import { TARGETS, dbColumns } from "./live.mjs";

for (const t of TARGETS) {
  const c = await dbColumns(t, t.schema, "ie_people_imported");
  console.log(t.kind, JSON.stringify(c).slice(0, 2000));
}
