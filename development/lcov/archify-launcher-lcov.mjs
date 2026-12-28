#!/usr/bin/env node
// Turns the V8 coverage the Go launcher tests (takt/archify/launcher_test.go)
// leave under NODE_V8_COVERAGE into LCOV for the Archify launcher source.
//
// Each test copies the launcher byte for byte into a temporary home, at
// model.ArchifyLauncherRelPath, and runs it there. This script keeps only the
// coverage of those copies, points each at the catalog source it was copied
// from, and has c8 report it with repository-relative paths, as Sonar reads
// them. It fails when no launcher run was recorded, so a missing step never
// reports as 0% covered.
//
// Usage: node development/lcov/archify-launcher-lcov.mjs <v8-dir> <out.lcov>
import { spawnSync } from 'node:child_process';
import { mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(here, '../..');
const sourceRel = 'takt/catalog/assets/skills/takt-archify/scripts/archify.mjs';
// Must follow model.ArchifyLauncherRelPath.
const deployedSuffix = '/.config/opencode/skills/takt-archify/scripts/archify.mjs';

const [v8Dir, outFile] = process.argv.slice(2);
if (!v8Dir || !outFile) {
  process.stderr.write('usage: archify-launcher-lcov.mjs <v8-dir> <out.lcov>\n');
  process.exit(2);
}

const sourceURL = pathToFileURL(path.join(repo, sourceRel)).href;
const remapped = mkdtempSync(path.join(tmpdir(), 'archify-launcher-v8-'));
let runs = 0;
for (const name of readdirSync(v8Dir).filter((file) => file.endsWith('.json'))) {
  const report = JSON.parse(readFileSync(path.join(v8Dir, name), 'utf8'));
  const result = report.result
    .filter((script) => script.url.startsWith('file://') && script.url.endsWith(deployedSuffix))
    .map((script) => ({ ...script, url: sourceURL }));
  if (result.length === 0) continue;
  runs += result.length;
  writeFileSync(path.join(remapped, name), JSON.stringify({ result }));
}
if (runs === 0) {
  rmSync(remapped, { recursive: true, force: true });
  process.stderr.write(`no launcher run under ${v8Dir} ends with ${deployedSuffix}\n`);
  process.exit(1);
}

const reportDir = mkdtempSync(path.join(tmpdir(), 'archify-launcher-lcov-'));
const c8 = spawnSync(process.execPath, [
  path.join(here, 'node_modules/c8/bin/c8.js'), 'report',
  '--temp-directory', remapped,
  '--report-dir', reportDir,
  '--reporter', 'lcovonly',
  '--include', sourceRel,
], { cwd: repo, stdio: 'inherit' });
rmSync(remapped, { recursive: true, force: true });
if (c8.status !== 0) {
  rmSync(reportDir, { recursive: true, force: true });
  process.exit(c8.status ?? 1);
}
const lcov = readFileSync(path.join(reportDir, 'lcov.info'), 'utf8')
  .replaceAll(`SF:${path.join(repo, sourceRel)}`, `SF:${sourceRel}`);
rmSync(reportDir, { recursive: true, force: true });
if (!lcov.includes(`SF:${sourceRel}\n`)) {
  process.stderr.write(`c8 reported no coverage for ${sourceRel}\n`);
  process.exit(1);
}
writeFileSync(outFile, lcov);
process.stdout.write(`${runs} launcher runs → ${outFile}\n`);
