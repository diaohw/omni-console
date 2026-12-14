/** 表格数据的导出格式与值处理：数据页和导入/导出向导共用。 */

export function formatDisplay(v: unknown): string {
  if (v === null || v === undefined) return "NULL";
  if (typeof v === "object") return JSON.stringify(v);
  return String(v);
}

export function isNumericType(dataType: string): boolean {
  return /int|float|double|decimal|numeric|real|bigint|smallint|tinyint|number/i.test(
    dataType
  );
}

export function parseValue(v: string): unknown {
  if (v === "" || v.toLowerCase() === "null") return null;
  return v;
}

export function csvCell(v: unknown): string {
  const s = formatDisplay(v);
  if (s.includes(",") || s.includes('"') || s.includes("\n")) {
    return '"' + s.replace(/"/g, '""') + '"';
  }
  return s;
}

export function sqlVal(v: unknown): string {
  if (v === null || v === undefined) return "NULL";
  if (typeof v === "number" || typeof v === "boolean") return String(v);
  return "'" + String(v).replace(/'/g, "''") + "'";
}

export function escapeXml(s: string): string {
  return s
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&apos;");
}

export function buildHtmlTable(headers: string[], rows: unknown[][], title: string): string {
  const esc = (v: unknown) =>
    formatDisplay(v)
      .replace(/&/g, "&amp;")
      .replace(/</g, "&lt;")
      .replace(/>/g, "&gt;");
  const head = headers.map((h) => `<th>${esc(h)}</th>`).join("");
  const body = rows
    .map((r) => `<tr>${r.map((v) => `<td>${esc(v)}</td>`).join("")}</tr>`)
    .join("\n");
  return `<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="UTF-8">
<title>${esc(title)}</title>
<style>
  body{font-family:system-ui,-apple-system,"Segoe UI",sans-serif;padding:24px;color:#1e293b}
  h1{font-size:18px;margin:0 0 16px}
  table{border-collapse:collapse;width:100%;font-size:13px}
  th,td{border:1px solid #e2e8f0;padding:6px 10px;text-align:left;white-space:nowrap}
  th{background:#f1f5f9;font-weight:600}
  tr:nth-child(even){background:#f8fafc}
</style>
</head>
<body>
<h1>${esc(title)}</h1>
<table>
<thead><tr>${head}</tr></thead>
<tbody>
${body}
</tbody>
</table>
</body>
</html>`;
}

export function downloadFile(filename: string, content: string) {
  const blob = new Blob(["\ufeff" + content], { type: "text/plain;charset=utf-8" });
  const url = URL.createObjectURL(blob);
  const a = document.createElement("a");
  a.href = url;
  a.download = filename;
  a.click();
  URL.revokeObjectURL(url);
}

export type ExportFormat = "csv" | "json" | "xml" | "html" | "sql" | "xlsx";

/**
 * 把「列名 + 行数据」按指定格式落成文件。
 * 数据页与导入/导出向导共用同一套格式，保证两处导出一致。
 */
export async function exportRows(
  table: string,
  columns: string[],
  rows: unknown[][],
  format: ExportFormat
) {
  const base = `table_${table}`;
  const objects = rows.map((row) => {
    const obj: Record<string, unknown> = {};
    columns.forEach((c, ci) => {
      obj[c] = row[ci];
    });
    return obj;
  });
  switch (format) {
    case "csv":
      downloadFile(
        `${base}.csv`,
        [columns.join(","), ...rows.map((r) => r.map(csvCell).join(","))].join("\n")
      );
      break;
    case "json":
      downloadFile(`${base}.json`, JSON.stringify(objects, null, 2));
      break;
    case "sql": {
      const cols = columns.join(", ");
      const lines = rows.map(
        (r) => `INSERT INTO \`${table}\` (${cols}) VALUES (${r.map(sqlVal).join(", ")});`
      );
      downloadFile(`${base}.sql`, lines.join("\n"));
      break;
    }
    case "xml": {
      const body = objects
        .map(
          (o) =>
            "  <row>\n" +
            Object.entries(o)
              .map(([k, v]) => `    <${k}>${escapeXml(formatDisplay(v))}</${k}>`)
              .join("\n") +
            "\n  </row>"
        )
        .join("\n");
      downloadFile(
        `${base}.xml`,
        `<?xml version="1.0" encoding="UTF-8"?>\n<rows>\n${body}\n</rows>`
      );
      break;
    }
    case "html":
      downloadFile(`${base}.html`, buildHtmlTable(columns, rows, table));
      break;
    case "xlsx": {
      const XLSX = await import("xlsx");
      const ws = XLSX.utils.aoa_to_sheet([
        columns,
        ...rows.map((r) =>
          r.map((v) => (v === null || v === undefined ? "" : formatDisplay(v)))
        ),
      ]);
      const wb = XLSX.utils.book_new();
      XLSX.utils.book_append_sheet(wb, ws, table.slice(0, 31));
      XLSX.writeFile(wb, `${base}.xlsx`);
      break;
    }
  }
}
