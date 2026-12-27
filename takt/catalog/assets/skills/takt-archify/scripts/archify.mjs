#!/usr/bin/env node
// Takt's launcher for the Archify CLI it installs next to this skill. It runs
// the upstream CLI with update checks off, since Takt pins the version, and
// owns every output location of the read-only analysis: check, task and drift
// write into a fresh private directory under the temporary directory, never
// where an agent points them, and baseline changes are refused so they stay
// the user's decision. Commands check prints for follow-up are rewritten to
// this launcher, so an agent runs them exactly as printed; a rewritten task
// command carries the check's own arguments, so an analysis regenerated for it
// uses the same settings.
import { spawnSync } from 'node:child_process';
import { existsSync, mkdtempSync, realpathSync } from 'node:fs';
import { homedir, tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const self = fileURLToPath(import.meta.url);
const upstream = path.resolve(path.dirname(self), '../../archify/bin/archify.mjs');
const env = { ...process.env, ARCHIFY_UPDATE_CHECK_DISABLED: '1' };
const runPrefix = 'takt-archify-';
const analyses = new Set(['check', 'task', 'drift']);
const baselineFlags = ['--update-baseline', '--accept', '--revoke'];
// task options that take no value; every other task option takes one.
const taskFlags = new Set(['--require-valid', '--json']);
// The launcher-owned task option holding the check arguments an analysis
// was made with, consumed before upstream sees the command.
const replayFlag = '--takt-replay';

// A single quote inside a single-quoted shell word: close, escape, reopen.
const quotedQuote = String.raw`'\''`;
const quote = (value) => (/^[A-Za-z0-9_./:=@+-]+$/.test(value) ? value : `'${value.replaceAll("'", quotedQuote)}'`);
const relative = path.relative(homedir(), self);
const launcher = relative.startsWith('..') || path.isAbsolute(relative) ? `node ${quote(self)}` : `node ~/${relative}`;
const named = (args, flag) => args.some((arg) => arg === flag || arg.startsWith(`${flag}=`));
const valueOf = (args, flag) => {
  const index = args.indexOf(flag);
  return index >= 0 ? args[index + 1] : undefined;
};

function refuse(message) {
  process.stderr.write(`Takt: ${message}\n`);
  process.exit(2);
}

// guard refuses the options the launcher owns or leaves to the user.
function guard(sub, args) {
  if (named(args, '--out')) refuse(`the launcher chooses where ${sub} writes; run it again without --out.`);
  const change = baselineFlags.find((flag) => named(args, flag));
  if (change) {
    refuse(`${change} changes the project's analysis baseline. Baseline mutation requires explicit user approval from an interlocutor; read-only roles use read-only analysis commands only. Once approved, run: `
      + ['node', upstream, 'code-analysis', sub, ...args].map(quote).join(' '));
  }
}

function run(args, { capture = false } = {}) {
  const result = spawnSync(process.execPath, [upstream, ...args], {
    env,
    encoding: 'utf8',
    maxBuffer: 1 << 28,
    stdio: capture ? ['inherit', 'pipe', 'inherit'] : 'inherit',
  });
  if (result.error) refuse(`cannot run Archify at ${upstream}: ${result.error.message}`);
  return result;
}

const freshRun = () => mkdtempSync(path.join(tmpdir(), runPrefix));

// check writes the analysis a later task reads, so it always has a directory,
// answers in JSON, and reports findings without failing the command.
function checkArgs(args, out) {
  return [...args, '--out', out,
    ...(named(args, '--json') ? [] : ['--json']),
    ...(named(args, '--fail-on') ? [] : ['--fail-on', 'never'])];
}

// The follow-up commands check prints name the upstream CLI by its absolute
// path; they are rewritten to this launcher, and a task command also carries
// replay, the check's own arguments.
function rewrite(value, prefixes, replay) {
  if (typeof value === 'string') {
    const prefix = prefixes.find((p) => value.startsWith(p));
    if (!prefix) return value;
    const rest = value.slice(prefix.length);
    return rest.startsWith('code-analysis task ') ? `${launcher} ${rest} ${replayFlag} ${replay}` : `${launcher} ${rest}`;
  }
  if (Array.isArray(value)) return value.map((item) => rewrite(item, prefixes, replay));
  if (value && typeof value === 'object') {
    return Object.fromEntries(Object.entries(value).map(([key, item]) => [key, rewrite(item, prefixes, replay)]));
  }
  return value;
}

const encodeReplay = (args) => Buffer.from(JSON.stringify(args)).toString('base64url');

// takeReplay removes the launcher-owned replay option from task arguments and
// returns the check arguments it carries, if any.
function takeReplay(args) {
  const index = args.indexOf(replayFlag);
  if (index < 0) return { args, replay: undefined };
  let replay;
  try {
    replay = JSON.parse(Buffer.from(args[index + 1] ?? '', 'base64url').toString('utf8'));
  } catch {
    replay = undefined;
  }
  if (!Array.isArray(replay) || replay.some((arg) => typeof arg !== 'string')) {
    refuse(`${replayFlag} does not hold the arguments of a check; run code-analysis check again.`);
  }
  guard('check', replay);
  return { args: [...args.slice(0, index), ...args.slice(index + 2)], replay };
}

function check(args) {
  const result = run(['code-analysis', 'check', ...checkArgs(args, freshRun())], { capture: true });
  let report;
  try {
    report = JSON.parse(result.stdout);
  } catch {
    process.stdout.write(result.stdout);
    return result.status;
  }
  const clis = new Set([upstream]);
  try {
    clis.add(realpathSync(upstream));
  } catch {
    // The upstream path was already reported by the run itself.
  }
  const prefixes = [...clis].map((cli) => `node ${quote(cli)} `);
  process.stdout.write(`${JSON.stringify(rewrite(report, prefixes, encodeReplay(args)), null, 2)}\n`);
  return result.status;
}

// A sandboxed shell's temporary directory lasts one call, so the analysis a
// printed task command names can be gone: it is analyzed again, with the
// arguments of the check that printed it, or the defaults for --root.
function task(args) {
  const { args: forwarded, replay } = takeReplay(args);
  const resolved = [...forwarded];
  for (let i = 0; i < resolved.length; i++) {
    const arg = resolved[i];
    if (arg.startsWith('--')) {
      if (!taskFlags.has(arg)) i++;
      continue;
    }
    if (path.basename(arg).startsWith(runPrefix) && !existsSync(arg)) {
      const root = valueOf(resolved, '--root') ?? '.';
      const out = freshRun();
      process.stderr.write(`Takt: the analysis at ${arg} is gone; analyzing ${root} again.\n`);
      const analysis = run(['code-analysis', 'check', ...checkArgs(replay ?? [root], out)], { capture: true });
      if (analysis.status !== 0) {
        process.stdout.write(analysis.stdout);
        return analysis.status;
      }
      resolved[i] = out;
    }
    break;
  }
  return run(['code-analysis', 'task', ...resolved]).status;
}

function main(args) {
  const [command, sub, ...rest] = args;
  if (command !== 'code-analysis' || !analyses.has(sub)) return run(args).status;
  guard(sub, rest);
  switch (sub) {
    case 'check':
      return check(rest);
    case 'task':
      return task(rest);
    default:
      return run(['code-analysis', 'drift', ...rest, '--out', path.join(freshRun(), 'drift')]).status;
  }
}

process.exitCode = main(process.argv.slice(2)) ?? 1;
