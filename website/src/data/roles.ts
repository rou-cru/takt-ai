/** Catalog agents, named without the takt- prefix. */
export type Role =
  | "takt"
  | "pm"
  | "analyst"
  | "product-designer"
  | "architect"
  | "spec"
  | "tpm"
  | "qa"
  | "dev"
  | "fix"
  | "simplify"
  | "test"
  | "verify"
  | "judge"
  | "explorer"
  | "mutation"
  | "quality";

/** Close hues hint that each role can run its own model. */
export const ROLE_TONE: Record<Role, string> = {
  takt: "var(--color-petrol-300)",
  pm: "var(--color-petrol-300)",
  analyst: "var(--color-petrol-300)",
  spec: "var(--color-petrol-300)",
  tpm: "var(--color-petrol-300)",
  qa: "var(--color-petrol-300)",
  "product-designer": "var(--color-tone-indigo)",
  architect: "var(--color-tone-blue)",
  test: "var(--color-tone-blue)",
  verify: "var(--color-tone-blue)",
  judge: "var(--color-tone-blue)",
  explorer: "var(--color-tone-blue)",
  mutation: "var(--color-tone-blue)",
  quality: "var(--color-tone-blue)",
  dev: "var(--color-tone-green)",
  fix: "var(--color-tone-green)",
  simplify: "var(--color-tone-green)",
};
