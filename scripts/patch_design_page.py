# -*- coding: utf-8 -*-
"""设计表：从弹窗改为独立路由页面。"""
import io

P = r"E:\Workspace\omni-console\frontend\src\pages\SqlWorkbench\index.tsx"
src = io.open(P, encoding="utf-8").read()

# 1) openDesigner 改为跳转
OLD_FN = """  const openDesigner = (table: string | null) => {
    setDesignerTable(table);
    setDesignerVisible(true);
  };"""
NEW_FN = """  // 设计表：跳转到独立页面（替代原弹窗）
  const openDesigner = (table: string | null) => {
    const schema = currentDb || conn?.database || "";
    const qs = new URLSearchParams();
    if (schema) qs.set("schema", schema);
    if (table) qs.set("table", table);
    navigate(`/sql/${connId}/design?${qs.toString()}`);
  };"""
assert OLD_FN in src, "openDesigner 未匹配"
src = src.replace(OLD_FN, NEW_FN, 1)

# 2) 删除设计师状态
src = src.replace(
    """  const [designerVisible, setDesignerVisible] = useState(false);
  const [designerTable, setDesignerTable] = useState<string | null>(null);
""",
    "",
)
src = src.replace("import TableDesigner from \"./TableDesigner\";\n", "")

# 3) 删除底部 Modal
OLD_MODAL = """      <Modal
        open={designerVisible}
        title={designerTable ? `修改表 - ${designerTable}` : "新建表"}
        onCancel={() => setDesignerVisible(false)}
        footer={null}
        width={720}
      >
        <TableDesigner
          connId={connId}
          schema={conn.database || ""}
          editTable={designerTable || undefined}
          onDone={() => setDataTable(null)}
          onClose={() => setDesignerVisible(false)}
        />
      </Modal>
"""
assert OLD_MODAL in src, "Modal 未匹配"
src = src.replace(OLD_MODAL, "", 1)

io.open(P, "w", encoding="utf-8").write(src)
print("ok")
