import js from "@eslint/js";
import globals from "globals";
import reactHooks from "eslint-plugin-react-hooks";
import reactRefresh from "eslint-plugin-react-refresh";
import tseslint from "typescript-eslint";

/**
 * 前端 lint 配置。
 *
 * 重点不是「格式好看」，而是拦住会让页面直接崩的问题：
 *  - react-hooks/rules-of-hooks + exhaustive-deps：条件调用 hook 会让生产构建
 *    在切换连接时整页白屏（Minified React error #310），这类问题 dev 模式常常不报；
 *  - no-undef / no-unused-vars：漏改别名后残留的变量名。
 * 纯风格规则（缩进、引号、行长）不启用，避免和历史代码互相打架。
 */
export default tseslint.config(
  { ignores: ["dist/**", "node_modules/**", "src/vite-env.d.ts"] },
  {
    files: ["**/*.{ts,tsx}"],
    extends: [js.configs.recommended, ...tseslint.configs.recommended],
    // 历史代码里的 eslint-disable 是当时刻意的决定：判定「无用」也不要自动删掉
    // （eslint --fix 会连带注释一起清掉，等 deps 真的变化时就没有护栏了）
    linterOptions: { reportUnusedDisableDirectives: "off" },
    languageOptions: {
      ecmaVersion: 2022,
      globals: { ...globals.browser, ...globals.node },
    },
    plugins: {
      "react-hooks": reactHooks,
      "react-refresh": reactRefresh,
    },
    rules: {
      ...reactHooks.configs.recommended.rules,
      "react-refresh/only-export-components": "off",
      // 项目里与后端约定用 any 接错误体，收紧收益低、噪音大
      "@typescript-eslint/no-explicit-any": "off",
      "@typescript-eslint/no-unused-vars": [
        "warn",
        { argsIgnorePattern: "^_", varsIgnorePattern: "^_", caughtErrors: "none" },
      ],
      "no-empty": ["warn", { allowEmptyCatch: true }],
      "no-control-regex": "off",
      "@typescript-eslint/no-unused-expressions": ["warn", { allowShortCircuit: true }],
    },
  }
);
