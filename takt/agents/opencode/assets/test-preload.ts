// Serves the plugins as Takt deploys them: Go renders their placeholders once, so tests import
// each plugin from its own path and coverage is reported against it.
import { plugin } from "bun"
import { mkdtempSync, readdirSync, readFileSync, rmSync } from "node:fs"
import { tmpdir } from "node:os"
import { join, resolve } from "node:path"
import { TAKT_AI, must } from "./test-support"

const REPO_ROOT = resolve(import.meta.dir, "../../../..")

const dir = mkdtempSync(join(tmpdir(), "takt-render-"))
const rendered = Bun.spawnSync(["go", "run", "./takt/agents/opencode/testdata/render", TAKT_AI, dir], { cwd: REPO_ROOT, stderr: "pipe" })
if (rendered.exitCode !== 0) throw new Error(`render the plugins: ${rendered.stderr.toString()}`)
const renderedFiles = readdirSync(dir, { recursive: true, withFileTypes: true }).filter((entry) => entry.isFile())
const contents = new Map(renderedFiles.map((entry) => {
  const file = join(entry.parentPath, entry.name)
  return [resolve(import.meta.dir, file.slice(dir.length + 1)), readFileSync(file, "utf8")]
}))
rmSync(dir, { recursive: true })

plugin({
  name: "render-takt-plugins",
  setup(build) {
    build.onLoad({ filter: new RegExp(`^(${[...contents.keys()].map(RegExp.escape).join("|")})$`) }, ({ path }) => ({
      contents: must(contents.get(path), `rendered ${path}`),
      loader: path.endsWith(".tsx") ? "tsx" : "ts",
    }))
  },
})
