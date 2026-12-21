// Renders the deploy-time placeholders of the plugins, so tests import them as deployed from their own path
// and coverage is reported against it.
import { plugin } from "bun"
import { readdirSync, readFileSync } from "node:fs"
import { resolve } from "node:path"
import { z } from "zod"

const MEMORY_TOOLS = { record: "takt_memory_record", read: "takt_memory_read" }
const MEMORY_WIRE = { tool_prefix: "takt_memory_", record: "record", bind: "bind", describe: "describe", admin_path: "/admin" }
const CREW_ROSTER = ["takt", "dev", "qa", "tpm", "verify"]
const VFS_ERROR_CODES = {
  failing_verdict: "failing_verdict",
  base_changed: "base_changed",
  recovery_required: "recovery_required",
  seat_unproven_model: "seat_unproven_model",
  missing_claim: "missing_claim",
  sensitive_path: "sensitive_path",
  abandon_child_changed: "abandon_child_changed",
}

const PromptAssetSchema = z.object({
  entries: z.array(z.object({ id: z.string(), owner: z.string(), text: z.string() })).optional(),
  tools: z.array(z.object({
    name: z.string(), owner: z.string(), description: z.string().optional(),
    params: z.record(z.string(), z.string()).optional(),
  })).optional(),
})
type PromptAssetFile = z.infer<typeof PromptAssetSchema>

// loadPromptBundles reads the single canonical YAML registry directly, so tests
// exercise the exact templates deployed into plugins without duplicating them.
function loadPromptBundles(): Record<string, Record<string, string>> {
  const dir = resolve(import.meta.dir, "../../../prompts/assets")
  const bundles: Record<string, Record<string, string>> = {}
  const add = (owner: string, key: string, value: string) => {
    bundles[owner] ??= {}
    bundles[owner][key] = value
  }
  for (const name of readdirSync(dir).sort()) {
    if (!name.endsWith(".yaml")) continue
    const doc: PromptAssetFile = PromptAssetSchema.parse(Bun.YAML.parse(readFileSync(resolve(dir, name), "utf8")))
    for (const entry of doc.entries ?? []) add(entry.owner, entry.id, entry.text)
    for (const tool of doc.tools ?? []) {
      if (tool.description) add(tool.owner, `tool.${tool.name}.description`, tool.description)
      for (const [param, desc] of Object.entries(tool.params ?? {})) {
        add(tool.owner, `tool.${tool.name}.param.${param}`, desc)
      }
    }
  }
  return bundles
}

const PluginUISchema = z.object({
  entries: z.array(z.object({ id: z.string(), owner: z.string(), text: z.string() })),
})

function loadPluginUIBundles(): Record<string, Record<string, string>> {
  const file = resolve(import.meta.dir, "../plugin_ui.yaml")
  const doc = PluginUISchema.parse(Bun.YAML.parse(readFileSync(file, "utf8")))
  const bundles: Record<string, Record<string, string>> = {}
  for (const entry of doc.entries) {
    bundles[entry.owner] ??= {}
    bundles[entry.owner][entry.id] = entry.text
  }
  return bundles
}

const PROMPTS = loadPromptBundles()
const UI_TEXTS = loadPluginUIBundles()

plugin({
  name: "render-takt-plugins",
  setup(build) {
    build.onLoad({ filter: /takt-vfs\.ts$/ }, ({ path }) => ({
      contents: readFileSync(path, "utf8")
        .replace(`"__TAKT_MEMORY_TOOLS__"`, JSON.stringify(MEMORY_TOOLS))
        .replace(`"__TAKT_VFS_SHELL_ENFORCED__"`, JSON.stringify(true))
        .replace(`"__TAKT_RESULT_AGENTS__"`, JSON.stringify(["__TAKT_RESULT_AGENTS__"]))
        .replace(`"__TAKT_VFS_AUTHORS__"`, JSON.stringify(["__TAKT_VFS_AUTHORS__"]))
        .replace(`"__TAKT_PROMPTS__"`, JSON.stringify(PROMPTS["plugin/takt-vfs"] ?? {}))
        .replace(`"__TAKT_UI_TEXTS__"`, JSON.stringify(UI_TEXTS["plugin/takt-vfs"] ?? {}))
        .replace(`"__TAKT_VFS_ERROR_CODES__"`, JSON.stringify(VFS_ERROR_CODES)),
      loader: "ts",
    }))
    build.onLoad({ filter: /takt-memory\.ts$/ }, ({ path }) => ({
      contents: readFileSync(path, "utf8")
        .replace(`"__TAKT_MEMORY_WIRE__"`, JSON.stringify(MEMORY_WIRE))
        .replace(`"__TAKT_CREW_ROSTER__"`, JSON.stringify(CREW_ROSTER))
        .replace(`"__TAKT_AI_BINARY__"`, JSON.stringify("takt-ai"))
        .replace(`"__TAKT_PROMPTS__"`, JSON.stringify(PROMPTS["plugin/takt-memory"] ?? {}))
        .replace(`"__TAKT_UI_TEXTS__"`, JSON.stringify(UI_TEXTS["plugin/takt-memory"] ?? {})),
      loader: "ts",
    }))
    build.onLoad({ filter: /takt-dag\.tsx$/ }, ({ path }) => ({
      contents: readFileSync(path, "utf8")
        .replace(`"__TAKT_PROMPTS__"`, JSON.stringify(PROMPTS["plugin/takt-dag"] ?? {}))
        .replace(`"__TAKT_UI_TEXTS__"`, JSON.stringify(UI_TEXTS["plugin/takt-dag"] ?? {})),
      loader: "tsx",
    }))
  },
})
