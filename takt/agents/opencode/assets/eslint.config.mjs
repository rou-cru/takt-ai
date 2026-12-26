import js from "@eslint/js";
import tseslint from "typescript-eslint";

export default tseslint.config(
  js.configs.recommended,
  ...tseslint.configs.recommended,
  {
    rules: {
      "@typescript-eslint/consistent-type-assertions": ["error", { assertionStyle: "never" }],
      "@typescript-eslint/no-non-null-assertion": "error",
    },
  },
  {
    ignores: ["**/*.test.ts", "history-fixture.ts", "test-support.ts", "test-preload.ts", "integration/**"],
    rules: {
      complexity: ["error", 15],
      // Every string of the plugins is a constant grouped with its relatives (takt-lib, the prompts
      // registry or the UI texts) and reused; none is written inside a function.
      "no-restricted-syntax": ["error",
        { selector: ":function :not(TSLiteralType) > Literal[raw=/^['\"]/]", message: "Inline string: use a grouped constant." },
        { selector: ":function TemplateElement[value.raw=/./]", message: "Inline template text: use a grouped constant." },
        { selector: ":function JSXText[value=/\\S/]", message: "Inline JSX text: use a grouped constant." },
      ],
    },
  },
  {
    files: ["takt-dag/tui.tsx"],
    rules: {
      "@typescript-eslint/no-unused-vars": ["error", { argsIgnorePattern: "^_" }],
    },
  },
);
