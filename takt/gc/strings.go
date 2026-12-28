// Copyright (C) 2025 Takt AI Contributors
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published by
// the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>.

package gc

// Source languages an analyzer covers.
const (
	langGo         = "go"
	langTypeScript = "typescript"
	langPython     = "python"
	langUnknown    = "unknown"
)

// Source file extensions mapped to their language.
const (
	extGo  = ".go"
	extTS  = ".ts"
	extTSX = ".tsx"
	extPy  = ".py"
)

// Analyzer tools whose output gc parses, plus the session snapshot's own pseudo-tool.
const (
	toolRuff            = "ruff"
	toolESLint          = "eslint"
	toolPylint          = "pylint"
	toolGolangCI        = "golangci-lint"
	toolDeadcode        = "deadcode"
	toolKnip            = "knip"
	toolJSCPD           = "jscpd"
	toolVulture         = "vulture"
	toolSessionSnapshot = "session-snapshot"
	// sessionSnapshotVersion is the version the session snapshot pseudo-tool reports.
	sessionSnapshotVersion = "1"
	// golangciConfigMarker names golangci-lint configuration files.
	golangciConfigMarker = "golangci"
)

// Finding rules, kinds and investigation markers.
const (
	ruleUnreachable         = "unreachable"
	ruleUnusedFile          = "unused-file"
	ruleUnusedExport        = "unused-export"
	ruleDuplicate           = "duplicate"
	ruleUnused              = "unused"
	ruleNewAnalysisOverride = "new-analysis-override"
	kindFunction            = "function"
	kindMethod              = "method"
	investigationNone       = "uninvestigated"
	// pylintFatalPrefix and pylintErrorPrefix mark pylint messages that mean the analysis failed.
	pylintFatalPrefix = "F"
	pylintErrorPrefix = "E"
)

// Finding identity composition.
const (
	idSeparator            = ":"
	symbolSeparator        = "#"
	qualifiedNameSeparator = "."
	findingDigestFmt       = "%s:%s:%s:%s:%d"
	integrityIDFmt         = "integrity:%s:%d"
)

// Prompt registry entries gc renders.
const (
	promptEvidenceDeadcode         = "gc.evidence.deadcode"
	promptEvidenceKnipUnusedFile   = "gc.evidence.knip_unused_file"
	promptEvidenceKnipUnusedExport = "gc.evidence.knip_unused_export"
	promptEvidenceJSCPDDuplicate   = "gc.evidence.jscpd_duplicate"
	promptGapNoAnalyzer            = "gc.gap.no_analyzer_for_file_type"
	promptGapNoCodegraph           = "gc.gap.no_codegraph"
	promptCoverageDeadcodeBlind    = "gc.coverage.deadcode_blind"
	promptConflictingInvestigation = "refusal.gc.conflicting_investigation"
)

// Control-record tokens: closure outcomes, reversion signal and policy.
const (
	closureCompleted          = "completed"
	closureDiscarded          = "discarded"
	reeditSignalPrefix        = "cycle_reedit:"
	mandateReversionPolicyRef = "gc.mandate-reversion-rate"
)

// jsonObjectPrefix opens a JSON object in CodeGraph output.
const jsonObjectPrefix = "{"

// Go toolchain argv tokens accepted for analyzers.
const (
	goBinary         = "go"
	goTool           = "tool"
	goList           = "list"
	goVersion        = "version"
	deadcodeJSONFlag = "-json"
	goAllPackages    = "./..."
	localExecPrefix  = "./"
)

// Test file naming conventions excluded from analysis.
const (
	testStemSuffix    = "_test"
	testStemPrefix    = "test_"
	pytestConftest    = "conftest.py"
	testDotStemSuffix = ".test"
	specDotStemSuffix = ".spec"
)

// testDirs names directories whose contents are tests.
var testDirs = []string{"test", "tests", "__tests__", "testdata"}

// snapshotSkippedDirs names directories never snapshotted.
var snapshotSkippedDirs = []string{".git", "node_modules", ".venv", "venv", "vendor", ".codegraph"}

// analysisConfigMarkers name analyzer configuration files by substring.
var analysisConfigMarkers = []string{toolESLint, golangciConfigMarker, toolKnip, toolRuff, toolPylint, toolJSCPD, toolVulture}

// analysisConfigFiles names project files that configure analysis.
var analysisConfigFiles = []string{"pyproject.toml", "package.json", "tsconfig.json", "gc.json"}

// offlineToolEnv keeps analyzer and check runs from reaching the network.
var offlineToolEnv = []string{"GOPROXY=off", "GOSUMDB=off", "GOTOOLCHAIN=local", "npm_config_offline=true", "UV_OFFLINE=1", "PIP_NO_INDEX=1"}

// AST extraction commands run under the project's own interpreters.
const (
	pythonVenvBinary   = "./.venv/bin/python"
	pythonIsolatedFlag = "-I"
	pythonCommandFlag  = "-c"
	nodeEvalFlag       = "-e"
	endOfOptions       = "--"
	pythonSymbolScript = `import ast,json,sys
root=ast.parse(open(sys.argv[1]).read()); out=[]
def walk(node,prefix=''):
 for child in ast.iter_child_nodes(node):
  if isinstance(child,(ast.FunctionDef,ast.AsyncFunctionDef,ast.ClassDef)):
   name=prefix+child.name; out.append(dict(name=name,line=child.lineno,end=child.end_lineno,exported=not child.name.startswith('_'))); walk(child,name+'.')
  else: walk(child,prefix)
walk(root); print(json.dumps(out))`
	typeScriptSymbolScript = `const ts=require('./node_modules/typescript'); const fs=require('fs'); const path=process.argv[1]; const f=ts.createSourceFile(path,fs.readFileSync(path,'utf8'),ts.ScriptTarget.Latest,true); if(f.parseDiagnostics.length) throw Error('TypeScript parse failure'); const named=new Set(); for(const s of f.statements){if(ts.isExportDeclaration(s)&&!s.moduleSpecifier&&s.exportClause&&ts.isNamedExports(s.exportClause))for(const e of s.exportClause.elements)named.add((e.propertyName??e.name).text); if(ts.isExportAssignment(s)&&ts.isIdentifier(s.expression))named.add(s.expression.text)} const out=[]; function walk(n,p=''){let name=n.name?.getText(f); if(name&&(ts.isFunctionDeclaration(n)||ts.isMethodDeclaration(n)||ts.isClassDeclaration(n)||ts.isVariableDeclaration(n))){out.push({name:p+name,line:f.getLineAndCharacterOfPosition(n.getStart(f)).line+1,end:f.getLineAndCharacterOfPosition(n.end).line+1,exported:(ts.getCombinedModifierFlags(n)&ts.ModifierFlags.Export)!==0||(p===''&&named.has(name))});p+=name+'.'} ts.forEachChild(n,c=>walk(c,p));} walk(f); console.log(JSON.stringify(out));`
)
