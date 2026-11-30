import { defineConfig } from "vite-plus";

const ignoredPaths = [".alchemy/**", "node_modules/**"];

export default defineConfig({
  fmt: { ignorePatterns: ignoredPaths },
  lint: {
    ignorePatterns: ignoredPaths,
    options: { typeAware: true, typeCheck: true },
    plugins: ["typescript", "unicorn", "oxc"],
    rules: {
      "typescript/no-explicit-any": "error",
      "typescript/no-floating-promises": "error",
      "typescript/restrict-template-expressions": "error",
    },
  },
});
